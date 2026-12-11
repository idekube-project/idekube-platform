package storage

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
)

func newTestVolumes(t *testing.T, oss objectstore.Settings, archiveCfg ArchiveSettings) *Volumes {
	t.Helper()
	st := settings.NewStore(nil, "")
	if err := st.Register(settings.New(objectstore.Section.Name(), objectstore.Section.Title(), func() objectstore.Settings { return oss })); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(settings.New(ArchiveSection.Name(), ArchiveSection.Title(), func() ArchiveSettings { return archiveCfg })); err != nil {
		t.Fatal(err)
	}
	return &Volumes{
		d: &module.Deps{
			Settings: st,
			Objects:  objectstore.New(st),
		},
	}
}

func tripObjectStoreBreaker(t *testing.T, o *objectstore.Store) {
	t.Helper()
	for range 3 {
		_ = o.Check(t.Context())
	}
	if o.Available() {
		t.Fatal("expected object store circuit breaker to be open")
	}
}

func assertAPIError(t *testing.T, err error, status int, code string) {
	t.Helper()
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != status || apiErr.Code != code {
		t.Fatalf("got error %v, want status=%d code=%q", err, status, code)
	}
}

func TestArchiveAndRestoreDegradedOSS(t *testing.T) {
	// Unconfigured OSS answers 409 object_storage_unset on both archive and restore.
	unset := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{AfterDays: 30})
	_, err := unset.archive(t.Context(), nil, store.Volume{})
	assertAPIError(t, err, http.StatusConflict, "object_storage_unset")
	_, err = unset.restore(t.Context(), nil, nil, store.Volume{}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusConflict, "object_storage_unset")
	if err := unset.archiveIdle(t.Context(), &jobs.Job{Kind: idleArchive}); err != nil {
		t.Fatalf("archiveIdle with unset OSS: %v", err)
	}

	// Open circuit breaker answers 502 object_storage_unreachable and skips archiveIdle.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	degraded := newTestVolumes(t, objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}, ArchiveSettings{AfterDays: 30})
	tripObjectStoreBreaker(t, degraded.d.Objects)

	_, err = degraded.archive(t.Context(), nil, store.Volume{})
	assertAPIError(t, err, http.StatusBadGateway, "object_storage_unreachable")

	_, err = degraded.restore(t.Context(), nil, nil, store.Volume{}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusBadGateway, "object_storage_unreachable")

	if err := degraded.archiveIdle(t.Context(), &jobs.Job{Kind: idleArchive}); err != nil {
		t.Fatalf("archiveIdle with degraded OSS returned error: %v", err)
	}
}

func TestArchivedFilter(t *testing.T) {
	cases := []struct {
		raw       string
		workspace string
		want      string
	}{
		{"", "", "exclude"},
		{"", "ws-1", "all"},
		{"exclude", "ws-1", "exclude"},
		{"only", "", "only"},
		{"all", "", "all"},
	}
	for _, tc := range cases {
		if got := archivedFilter(tc.raw, tc.workspace); got != tc.want {
			t.Fatalf("archivedFilter(%q, %q) = %q, want %q", tc.raw, tc.workspace, got, tc.want)
		}
	}
}

func TestRestoreValidation(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{
		Endpoint: "http://127.0.0.1:9000", Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}, ArchiveSettings{})

	// Non-archived volume is rejected.
	_, err := v.restore(t.Context(), nil, nil, store.Volume{}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusConflict, "volume_not_archived")

	// Deleted archived volume is rejected.
	arch := archiveArchived
	now := time.Now()
	_, err = v.restore(t.Context(), nil, nil, store.Volume{Archive: &arch, DeletedAt: &now}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusConflict, "volume_not_archived")

	// Volume whose archive upload finished but whose PVC is still releasing is rejected.
	_, err = v.restore(t.Context(), nil, nil, store.Volume{Archive: &arch, Phase: archiving}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusConflict, "volume_not_archived")

	// Archived volume with no worker requires worker_id.
	_, err = v.restore(t.Context(), nil, nil, store.Volume{Archive: &arch, Phase: archived}, api.Nullable[uuid.UUID]{})
	assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
}

func TestShareAccessValidation(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	rwo := store.Volume{Shared: false}
	for _, access := range []string{accessRO, accessRW} {
		err := v.share(t.Context(), nil, nil, rwo, uuid.New(), access)
		assertAPIError(t, err, http.StatusUnprocessableEntity, "volume_not_shareable")
	}
}

func TestMountPathValidationAndFailedRequeueZero(t *testing.T) {
	if applied[workerv1.Phase_PHASE_FAILED].Requeue != 0 {
		t.Fatalf("failed volume/clone rows must park with Requeue=0, got %v", applied[workerv1.Phase_PHASE_FAILED].Requeue)
	}
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	for _, bad := range []string{"/", "/etc", "/etc/passwd", "/proc/self", "/var/run/docker.sock", "/data/../etc", "/data,ro", "/data/"} {
		_, _, err := v.Remount(t.Context(), nil, Mounter{Workspace: "ws-1"}, []Mount{{VolumeID: "vol-1", MountPath: bad}})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
	}
}

func TestGCArchivesDeletesOnlyOldOrphans(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	activeID := uuid.New()
	recentOrphanID := uuid.New()
	oldOrphanID := uuid.New()

	type s3Obj struct {
		key string
		mod time.Time
	}
	var mu sync.Mutex
	objects := []s3Obj{
		{key: "archives/vol-active/" + activeID.String() + "/manifest", mod: now.Add(-5 * time.Hour)},
		{key: "archives/vol-recent/" + recentOrphanID.String() + "/part-00001", mod: now.Add(-30 * time.Minute)},
		{key: "archives/vol-old/" + oldOrphanID.String() + "/manifest", mod: now.Add(-4 * time.Hour)},
		{key: "archives/vol-old/" + oldOrphanID.String() + "/part-00001", mod: now.Add(-3 * time.Hour)},
		{key: "archives/not-a-transfer.txt", mod: now.Add(-10 * time.Hour)},
	}
	var deleted []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost && r.URL.Query().Has("delete") {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Objects []struct {
					Key string `xml:"Key"`
				} `xml:"Object"`
			}
			_ = xml.Unmarshal(body, &req)
			for _, o := range req.Objects {
				deleted = append(deleted, o.Key)
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)
			return
		}
		pfx := r.URL.Query().Get("prefix")
		var b strings.Builder
		b.WriteString(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>false</IsTruncated>`)
		for _, o := range objects {
			if strings.HasPrefix(o.key, pfx) {
				fmt.Fprintf(&b, `<Contents><Key>%s</Key><Size>1024</Size><LastModified>%s</LastModified></Contents>`,
					o.key, o.mod.Format(time.RFC3339))
			}
		}
		b.WriteString(`</ListBucketResult>`)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, b.String())
	}))
	defer srv.Close()

	v := newTestVolumes(t, objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}, ArchiveSettings{})

	job := &jobs.Job{Kind: gcArchive}
	err := v.gcArchivesWith(t.Context(), job, now, func(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
		return map[uuid.UUID]struct{}{activeID: {}}, nil
	})
	if err != nil {
		t.Fatalf("gcArchivesWith failed: %v", err)
	}
	wantPrefix := "archives/vol-old/" + oldOrphanID.String() + "/"
	if len(deleted) != 2 {
		t.Fatalf("deleted = %v, want 2 orphan objects under %s", deleted, wantPrefix)
	}
	for _, k := range deleted {
		if !strings.HasPrefix(k, wantPrefix) {
			t.Fatalf("unexpected deleted key %q, want prefix %q", k, wantPrefix)
		}
	}
}
