package storage

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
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
	_, err = unset.restore(t.Context(), nil, nil, store.Volume{})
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

	_, err = degraded.restore(t.Context(), nil, nil, store.Volume{})
	assertAPIError(t, err, http.StatusBadGateway, "object_storage_unreachable")

	if err := degraded.archiveIdle(t.Context(), &jobs.Job{Kind: idleArchive}); err != nil {
		t.Fatalf("archiveIdle with degraded OSS returned error: %v", err)
	}
}
