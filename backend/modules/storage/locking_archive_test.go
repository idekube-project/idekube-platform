package storage

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	coremigrations "github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
)

func openStorageTestSchema(t *testing.T, prefix string) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := prefix + "_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func waitStorageBlockedOnPID(t *testing.T, pool *pgxpool.Pool, holderPID int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var blocked bool
		err := pool.QueryRow(t.Context(),
			`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, holderPID).Scan(&blocked)
		if err == nil && blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for concurrent tx to block on holder pid %d", holderPID)
}

type fakeS3Obj struct {
	key string
	mod time.Time
}

func newFakeS3(t *testing.T, initial []fakeS3Obj) (*httptest.Server, *[]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	objs := make(map[string]fakeS3Obj, len(initial))
	for _, o := range initial {
		objs[o.key] = o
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
				delete(objs, o.Key)
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)
			return
		}
		pfx := r.URL.Query().Get("prefix")
		startAfter := r.URL.Query().Get("start-after")
		keys := make([]string, 0, len(objs))
		for k := range objs {
			if strings.HasPrefix(k, pfx) && (startAfter == "" || k > startAfter) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>false</IsTruncated>`)
		for _, k := range keys {
			o := objs[k]
			fmt.Fprintf(&b, `<Contents><Key>%s</Key><Size>1024</Size><LastModified>%s</LastModified></Contents>`,
				o.key, o.mod.Format(time.RFC3339))
		}
		b.WriteString(`</ListBucketResult>`)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, b.String())
	}))
	t.Cleanup(srv.Close)
	return srv, &deleted, &mu
}

func TestGCArchivesUsesPrimaryPoolNotReadReplica(t *testing.T) {
	primary := openStorageTestSchema(t, "gc_primary")
	replica := openStorageTestSchema(t, "gc_replica")
	ctx := t.Context()

	ddl := `CREATE TABLE volumes (id varchar(16) PRIMARY KEY, transfer_id uuid)`
	if _, err := primary.Exec(ctx, ddl); err != nil {
		t.Fatal(err)
	}
	if _, err := replica.Exec(ctx, ddl); err != nil {
		t.Fatal(err)
	}

	activeID := uuid.New()
	orphanID := uuid.New()
	// Primary has the active transfer; lagging read replica does NOT.
	if _, err := primary.Exec(ctx, `INSERT INTO volumes (id, transfer_id) VALUES ('vol-live', $1)`, activeID); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-5 * time.Hour).UTC()
	srv, deleted, mu := newFakeS3(t, []fakeS3Obj{
		{key: "archives/vol-live/" + activeID.String() + "/manifest", mod: old},
		{key: "archives/vol-dead/" + orphanID.String() + "/manifest", mod: old},
	})

	v := newTestVolumes(t, objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}, ArchiveSettings{})
	v.d.Pool = primary
	apiSrv := api.New(primary, v.d.Settings, apierr.NewErrors(), "test")
	apiSrv.SetReadPool(replica)
	v.api.Store(apiSrv)

	if err := v.gcArchives(ctx, &jobs.Job{Kind: gcArchive}); err != nil {
		t.Fatalf("gcArchives: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), (*deleted)...)
	mu.Unlock()
	wantOrphan := "archives/vol-dead/" + orphanID.String() + "/manifest"
	if len(got) != 1 || got[0] != wantOrphan {
		t.Fatalf("deleted = %v, want only orphan %q (primary active transfer must be preserved)", got, wantOrphan)
	}
}

func TestGCArchivesPaginationAdvancesCursorAndNeverStarvesOrphans(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	old := now.Add(-6 * time.Hour)

	activeSet := map[uuid.UUID]struct{}{}
	var objs []fakeS3Obj
	for i := 1; i <= 7; i++ {
		id := uuid.New()
		activeSet[id] = struct{}{}
		objs = append(objs, fakeS3Obj{
			key: fmt.Sprintf("archives/vol-%02d/%s/manifest", i, id.String()),
			mod: old,
		})
	}
	orphanID := uuid.New()
	orphanKey := fmt.Sprintf("archives/vol-08/%s/manifest", orphanID.String())
	objs = append(objs, fakeS3Obj{key: orphanKey, mod: old})

	srv, deleted, mu := newFakeS3(t, objs)
	v := newTestVolumes(t, objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}, ArchiveSettings{})
	job := &jobs.Job{Kind: gcArchive}

	activeFn := func(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
		out := map[uuid.UUID]struct{}{}
		for _, id := range ids {
			if _, ok := activeSet[id]; ok {
				out[id] = struct{}{}
			}
		}
		return out, nil
	}

	// Run 1: scans prefixes 1..3, advances cursor, deletes nothing.
	if err := v.gcArchivesPage(t.Context(), job, now, 3, activeFn); err != nil {
		t.Fatalf("run 1: %v", err)
	}
	c1 := v.loadGCCursor(t.Context())
	if !strings.HasPrefix(c1, "archives/vol-03/") {
		t.Fatalf("after run 1 cursor = %q, want prefix archives/vol-03/", c1)
	}
	mu.Lock()
	if len(*deleted) != 0 {
		t.Fatalf("run 1 unexpectedly deleted %v", *deleted)
	}
	mu.Unlock()

	// Run 2 fails mid-way on DB lookup -> cursor MUST NOT advance.
	if err := v.gcArchivesPage(t.Context(), job, now, 3, func(context.Context, []uuid.UUID) (map[uuid.UUID]struct{}, error) {
		return nil, errors.New("transient primary failure")
	}); err == nil {
		t.Fatal("expected run 2 error")
	}
	if got := v.loadGCCursor(t.Context()); got != c1 {
		t.Fatalf("cursor moved on failed run: got %q, want %q", got, c1)
	}

	// Run 2 retry: scans prefixes 4..6, advances cursor to vol-06.
	if err := v.gcArchivesPage(t.Context(), job, now, 3, activeFn); err != nil {
		t.Fatalf("run 2 retry: %v", err)
	}
	c2 := v.loadGCCursor(t.Context())
	if !strings.HasPrefix(c2, "archives/vol-06/") {
		t.Fatalf("after run 2 cursor = %q, want prefix archives/vol-06/", c2)
	}

	// Run 3: scans prefixes 7..8, deletes orphan #8, reaches end of listing and resets cursor to "".
	if err := v.gcArchivesPage(t.Context(), job, now, 3, activeFn); err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if got := v.loadGCCursor(t.Context()); got != "" {
		t.Fatalf("after reaching end cursor = %q, want empty string", got)
	}
	mu.Lock()
	gotDeleted := append([]string(nil), (*deleted)...)
	mu.Unlock()
	if len(gotDeleted) != 1 || gotDeleted[0] != orphanKey {
		t.Fatalf("deleted = %v, want [%s]", gotDeleted, orphanKey)
	}

	// Verify Valkey cursor persistence across two Volumes instances if Valkey is running locally.
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "redis://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "gc-test-"+uuid.NewString()[:8])
	if err == nil {
		t.Cleanup(b.Close)
		vA := newTestVolumes(t, objectstore.Settings{
			Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
			AccessKey: "k", SecretKey: "s", PathStyle: true,
		}, ArchiveSettings{})
		vB := newTestVolumes(t, objectstore.Settings{
			Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
			AccessKey: "k", SecretKey: "s", PathStyle: true,
		}, ArchiveSettings{})
		vA.d.Bus, vB.d.Bus = b, b
		vA.saveGCCursor(t.Context(), "")
		if err := vA.gcArchivesPage(t.Context(), job, now, 2, activeFn); err != nil {
			t.Fatalf("valkey run A: %v", err)
		}
		if curB := vB.loadGCCursor(t.Context()); !strings.HasPrefix(curB, "archives/vol-02/") {
			t.Fatalf("replica B loaded cursor %q from Valkey, want prefix archives/vol-02/", curB)
		}
		vA.saveGCCursor(t.Context(), "")
	}
}

func setupStorageLockDB(t *testing.T) (*pgxpool.Pool, *Volumes) {
	t.Helper()
	pool := openStorageTestSchema(t, "vol_lock_test")
	ctx := t.Context()

	st := settings.NewStore(nil, "")
	ev := events.New(nil)
	aud := audit.New(ev)
	own := &ownership.Registry{}
	deps := &module.Deps{
		Pool:      pool,
		Settings:  st,
		Events:    ev,
		Audit:     aud,
		Ownership: own,
		Metrics:   prometheus.NewRegistry(),
	}
	u := user.New(deps)
	tm := team.New(deps, u)
	wk := workers.New(deps)
	vol := New(deps, tm, wk)
	for _, entry := range append([]settings.Entry{objectstore.Section},
		append(wk.Module().Settings, append(tm.Module().Settings, vol.Module().Settings...)...)...) {
		if err := st.Register(entry); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []*module.Module{wk.Module(), u.Module(), tm.Module(), vol.Module()} {
		if err := ev.Declare(m.Name, m.Actions, m.Events); err != nil {
			t.Fatal(err)
		}
	}

	if err := coremigrations.Up(ctx, pool,
		coremigrations.Set{Name: "worker", FS: wk.Module().Migrations},
		coremigrations.Set{Name: "user", FS: u.Module().Migrations},
		coremigrations.Set{Name: "team", FS: tm.Module().Migrations},
	); err != nil {
		t.Fatalf("prereq migrations: %v", err)
	}
	// Minimal workspaces table referenced by storage mount migrations.
	if _, err := pool.Exec(ctx, `
		CREATE TABLE workspaces (
			id varchar(16) PRIMARY KEY,
			team_id uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
			created_by uuid,
			name varchar(128) NOT NULL DEFAULT '',
			worker_id uuid NOT NULL REFERENCES workers(id),
			desired varchar(16) NOT NULL DEFAULT 'stopped',
			phase varchar(16) NOT NULL DEFAULT 'stopped',
			deleted_at timestamptz
		)`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{
		"00001_storage.sql",
		"00002_worker_index.sql",
		"00003_mounts.sql",
		"00004_unbound.sql",
		"00005_lost.sql",
		"00006_capacity.sql",
		"00007_shares.sql",
		"00008_clone.sql",
		"00009_archive.sql",
		"00010_releases.sql",
		"00011_indexes.sql",
		"00012_sharing_and_restore.sql",
		"00013_indexes.sql",
		"00014_external_volumes.sql",
		"00015_mount_sub_path.sql",
		"00016_drop_redundant_team_index.sql",
		"00017_volume_state_machine.sql",
		"00018_clone_writers.sql",
		"00019_release_barrier.sql",
	} {
		raw, err := migrations.ReadFile("migrations/" + f)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("storage migration %s: %v", f, err)
		}
	}
	return pool, vol
}

func TestVolumeNameRejectsControlChars(t *testing.T) {
	v := newTestVolumes(t, objectstore.Settings{}, ArchiveSettings{})
	for _, bad := range []string{"bad\nvol", "bad\rvol", "bad\x00vol", "bad\tvol", "bad\x1bvol", "bad\x7f"} {
		_, err := v.create(t.Context(), nil, &authz.Principal{ID: uuid.New()}, uuid.New(), VolumeCreate{Name: bad, SizeMB: new(int64(1024))})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
		_, err = v.clone(t.Context(), nil, &authz.Principal{ID: uuid.New()}, "vol-1", VolumeClone{Name: bad})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
		_, err = v.update(t.Context(), nil, &authz.Principal{ID: uuid.New()}, store.Volume{ID: "vol-1", Name: "ok"}, VolumeUpdate{Name: &bad})
		assertAPIError(t, err, http.StatusUnprocessableEntity, "invalid")
	}
}

func TestVolumeCloneTOCTOUAndBidirectionalLockOrder(t *testing.T) {
	pool, v := setupStorageLockDB(t)
	ctx := t.Context()

	aliceID, bobID := uuid.New(), uuid.New()
	teamA, teamB := uuid.New(), uuid.New()
	workerID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice'), ($2, 'bob')`, aliceID, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'team-a'), ($2, 'team-b')`, teamA, teamB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, role) VALUES
			($1, $3, 'owner'), ($2, $3, 'member'),
			($2, $4, 'owner'), ($1, $4, 'member')
	`, teamA, teamB, aliceID, bobID); err != nil {
		t.Fatal(err)
	}
	workerCfg := `{"volume_classes":[{"name":"fast","storage_class":"fast-sc","shared":false,"expandable":true,"default":true}]}`
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, overrides, seen_at) VALUES ($1, 'w1', $2::jsonb, now())`, workerID, workerCfg); err != nil {
		t.Fatal(err)
	}

	alice := &authz.Principal{ID: aliceID, Username: "alice"}
	bob := &authz.Principal{ID: bobID, Username: "bob"}

	insertVol := func(id string, teamID, creator uuid.UUID) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, shared, worker_id, phase, bound_at)
			VALUES ($1, $2, $3, $4, 1024, 'fast', false, $5, 'ready', now())
		`, id, teamID, creator, "src-"+id, workerID); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Concurrent unshare while clone waits on team lock -> 404.
	insertVol("vol-unshare", teamA, aliceID)
	if _, err := pool.Exec(ctx, `INSERT INTO volume_shares (volume_id, team_id, access) VALUES ('vol-unshare', $1, 'clone')`, teamB); err != nil {
		t.Fatal(err)
	}
	// Remove bob from teamA so bob's access is ONLY via the share to teamB.
	if _, err := pool.Exec(ctx, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, teamA, bobID); err != nil {
		t.Fatal(err)
	}

	tx1 := db.Begin(pool)
	defer tx1.Rollback(ctx)
	var holderPID int
	if err := tx1.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx1, teamA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Exec(ctx, `DELETE FROM volume_shares WHERE volume_id = 'vol-unshare' AND team_id = $1`, teamB); err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := v.clone(ctx, tx, bob, "vol-unshare", VolumeClone{
				Name: "copy-unshared", TeamID: api.Nullable[uuid.UUID]{Value: teamB, Valid: true},
			})
			return err
		})
	}()
	waitStorageBlockedOnPID(t, pool, holderPID)
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, <-errCh, http.StatusNotFound, "not_found")

	// 2. Concurrent archive while clone waits on team lock -> 409 volume_archived.
	insertVol("vol-arch", teamA, aliceID)
	tx2 := db.Begin(pool)
	defer tx2.Rollback(ctx)
	if err := tx2.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx2, teamA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Exec(ctx, `UPDATE volumes SET archive = 'out', transfer_id = gen_random_uuid() WHERE id = 'vol-arch'`); err != nil {
		t.Fatal(err)
	}
	errCh = make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := v.clone(ctx, tx, alice, "vol-arch", VolumeClone{
				Name: "copy-arch", TeamID: api.Nullable[uuid.UUID]{Value: teamB, Valid: true},
			})
			return err
		})
	}()
	waitStorageBlockedOnPID(t, pool, holderPID)
	if err := tx2.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, <-errCh, http.StatusConflict, "volume_archived")

	// 3. Concurrent RWO workspace mount (InUse) while clone waits on team lock -> 409 volume_clone_busy.
	insertVol("vol-rwo", teamA, aliceID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, desired, phase)
		VALUES ('ws-run', $1, $2, 'runner', $3, 'running', 'running')
	`, teamA, aliceID, workerID); err != nil {
		t.Fatal(err)
	}
	tx3 := db.Begin(pool)
	defer tx3.Rollback(ctx)
	if err := tx3.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx3, teamA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx3.Exec(ctx, `
		INSERT INTO volume_mounts (volume_id, workspace_id, mount_path, shared, read_only)
		VALUES ('vol-rwo', 'ws-run', '/data', false, false)
	`); err != nil {
		t.Fatal(err)
	}
	errCh = make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := v.clone(ctx, tx, alice, "vol-rwo", VolumeClone{
				Name: "copy-rwo", TeamID: api.Nullable[uuid.UUID]{Value: teamB, Valid: true},
			})
			return err
		})
	}()
	waitStorageBlockedOnPID(t, pool, holderPID)
	if err := tx3.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, <-errCh, http.StatusConflict, "volume_clone_busy")

	// 4. Bidirectional concurrent cross-team clones (A -> B and B -> A): zero PostgreSQL deadlocks.
	insertVol("vol-a", teamA, aliceID)
	insertVol("vol-b", teamB, bobID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO volume_shares (volume_id, team_id, access) VALUES
			('vol-a', $2, 'clone'),
			('vol-b', $1, 'clone')
	`, teamA, teamB); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		wg.Go(func() {
			<-start
			errs <- db.In(ctx, pool, func(tx *db.Tx) error {
				_, err := v.clone(ctx, tx, alice, "vol-a", VolumeClone{
					Name: fmt.Sprintf("ab-%d", i), TeamID: api.Nullable[uuid.UUID]{Value: teamB, Valid: true},
				})
				return err
			})
		})
		wg.Go(func() {
			<-start
			errs <- db.In(ctx, pool, func(tx *db.Tx) error {
				_, err := v.clone(ctx, tx, alice, "vol-b", VolumeClone{
					Name: fmt.Sprintf("ba-%d", i), TeamID: api.Nullable[uuid.UUID]{Value: teamA, Valid: true},
				})
				return err
			})
		})
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("bidirectional clone round %d failed: %v", i, err)
			}
		}
	}

	// 5. v.create post-lock MayCreate TOCTOU: bob demoted to viewer in teamB while waiting on team lock -> 403.
	tx5 := db.Begin(pool)
	defer tx5.Rollback(ctx)
	if err := tx5.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx5, teamB); err != nil {
		t.Fatal(err)
	}
	if _, err := tx5.Exec(ctx, `UPDATE team_members SET role = 'viewer' WHERE team_id = $1 AND user_id = $2`, teamB, bobID); err != nil {
		t.Fatal(err)
	}
	errCh = make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := v.create(ctx, tx, bob, teamB, VolumeCreate{Name: "demoted-vol", SizeMB: new(int64(1024))})
			return err
		})
	}()
	waitStorageBlockedOnPID(t, pool, holderPID)
	if err := tx5.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertAPIError(t, <-errCh, http.StatusForbidden, "forbidden")

	// 6. Reconciler recording phase=ready + MarkBound (second UPDATE on volumes in
	// one tx, which triggers PostgreSQL's FK FOR KEY SHARE check on teams) must not
	// deadlock with a concurrent team.Lock -> LockVolumes caller (e.g. workspace create).
	if _, err := pool.Exec(ctx, `
		INSERT INTO volumes (id, team_id, created_by, name, size_mb, class, shared, worker_id, phase, bound_at, claims, lease_until, reconcile_at)
		VALUES ('vol-markbound', $1, $2, 'mb', 512, 'standard', false, $3, 'pending', NULL, 1, now() + interval '60 seconds', NULL)
	`, teamA, aliceID, workerID); err != nil {
		t.Fatal(err)
	}
	txTeam := db.Begin(pool)
	defer txTeam.Rollback(ctx)
	if _, err := team.Lock(ctx, txTeam, teamA); err != nil {
		t.Fatal(err)
	}

	txRec := db.Begin(pool)
	defer txRec.Rollback(ctx)
	var recPID int
	if err := txRec.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&recPID); err != nil {
		t.Fatal(err)
	}
	var claims int32
	if err := txRec.QueryRow(ctx, `SELECT claims FROM volumes WHERE id = 'vol-markbound' FOR NO KEY UPDATE`).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if _, err := txRec.Exec(ctx, `
		UPDATE volumes SET phase = 'ready', observed_generation = 1, lease_until = NULL, reconcile_at = NULL
		WHERE id = 'vol-markbound'
	`); err != nil {
		t.Fatal(err)
	}

	teamErr := make(chan error, 1)
	go func() {
		_, err := store.New(txTeam).LockVolumes(ctx, store.LockVolumesParams{Ids: []string{"vol-markbound"}})
		if err != nil {
			teamErr <- err
			return
		}
		teamErr <- txTeam.Commit(ctx)
	}()
	// Wait until txTeam (holding teamA) is genuinely blocked on txRec (holding vol-markbound).
	waitStorageBlockedOnPID(t, pool, recPID)

	if err := v.changed(ctx, txRec, "vol-markbound", "pending", "ready"); err != nil {
		t.Fatalf("MarkBound deadlocked or failed against concurrent team.Lock: %v", err)
	}
	if err := txRec.Commit(ctx); err != nil {
		t.Fatalf("reconcile commit failed: %v", err)
	}
	if err := <-teamErr; err != nil {
		t.Fatalf("team.Lock -> LockVolumes failed: %v", err)
	}
	var phase string
	var hasBound, hasLease bool
	if err := pool.QueryRow(ctx, `SELECT phase, bound_at IS NOT NULL, lease_until IS NOT NULL FROM volumes WHERE id = 'vol-markbound'`).Scan(&phase, &hasBound, &hasLease); err != nil {
		t.Fatal(err)
	}
	if phase != "ready" || !hasBound || hasLease {
		t.Fatalf("vol-markbound = (phase=%q bound=%v leased=%v), want (ready, true, false)", phase, hasBound, hasLease)
	}
}
