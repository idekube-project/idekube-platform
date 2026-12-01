package cluster

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

func openClusterTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "cluster_lock_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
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

func waitBlockedOnPID(t *testing.T, pool *pgxpool.Pool, holderPID int) {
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

func TestClusterResealCAS(t *testing.T) {
	pool := openClusterTestPool(t)
	ctx := t.Context()

	if _, err := pool.Exec(ctx, `
		CREATE TABLE cluster_clusters (
			id varchar(16) PRIMARY KEY,
			team_id uuid NOT NULL,
			created_by uuid,
			name varchar(128) NOT NULL,
			size integer NOT NULL DEFAULT 2,
			worker_id uuid NOT NULL,
			desired varchar(16) NOT NULL DEFAULT 'running',
			idle_timeout_s integer NOT NULL DEFAULT 0,
			stop_reason varchar(32) NOT NULL DEFAULT '',
			started_at timestamptz,
			ssh_key bytea NOT NULL,
			ssh_public varchar(256) NOT NULL DEFAULT '',
			shared_volume_id varchar(16),
			shared_path varchar(256) NOT NULL DEFAULT '',
			shared_read_only boolean NOT NULL DEFAULT false,
			created_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		t.Fatal(err)
	}

	oldKey := "old-cluster-signing-key-at-least-32-bytes!!"
	newKey := "new-cluster-signing-key-at-least-32-bytes!!"
	oldSigner := security.NewSigner(oldKey)
	newSigner := security.NewSigner(newKey, oldKey)

	c := &Clusters{d: &module.Deps{Pool: pool, Signer: newSigner}}
	teamID, workerID := uuid.New(), uuid.New()

	insertCluster := func(id string, sealed []byte) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO cluster_clusters (id, team_id, name, worker_id, ssh_key)
			VALUES ($1, $2, $3, $4, $5)`, id, teamID, "c-"+id, workerID, sealed); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Normal reseal updates stale key to fresh ciphertext preserving plaintext.
	plain1 := []byte("cluster-1-private-key")
	stale1 := oldSigner.Seal(plain1)
	insertCluster("cl-normal", stale1)

	var updated int
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		updated, err = c.reseal(ctx, tx)
		return err
	}); err != nil {
		t.Fatalf("reseal normal: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}
	var gotKey []byte
	if err := pool.QueryRow(ctx, `SELECT ssh_key FROM cluster_clusters WHERE id = 'cl-normal'`).Scan(&gotKey); err != nil {
		t.Fatal(err)
	}
	if newSigner.Stale(gotKey) {
		t.Fatal("expected cl-normal ssh_key to be resealed with current key")
	}
	opened, err := newSigner.Open(gotKey)
	if err != nil || !bytes.Equal(opened, plain1) {
		t.Fatalf("opened cl-normal = (%q, %v), want %q", opened, err, plain1)
	}

	// 2. Concurrent rotation to a fresh ciphertext between List and CAS Update:
	// reseal must observe 0 rows, reload fresh row, see !Stale, and NOT overwrite it.
	plain2Old := []byte("cluster-2-old-key")
	plain2Rotated := []byte("cluster-2-rotated-fresh-key")
	insertCluster("cl-race-fresh", oldSigner.Seal(plain2Old))
	rotatedFresh := newSigner.Seal(plain2Rotated)

	tx1 := db.Begin(pool)
	defer tx1.Rollback(ctx)
	var holderPID int
	if err := tx1.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Exec(ctx, `UPDATE cluster_clusters SET ssh_key = $2 WHERE id = $1`, "cl-race-fresh", rotatedFresh); err != nil {
		t.Fatal(err)
	}

	type res struct {
		n   int
		err error
	}
	resCh := make(chan res, 1)
	go func() {
		var n int
		err := db.In(ctx, pool, func(tx *db.Tx) error {
			var rerr error
			n, rerr = c.reseal(ctx, tx)
			return rerr
		})
		resCh <- res{n: n, err: err}
	}()

	waitBlockedOnPID(t, pool, holderPID)
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-resCh
	if got.err != nil {
		t.Fatalf("reseal race fresh: %v", got.err)
	}
	if got.n != 0 {
		t.Fatalf("reseal race fresh updated = %d, want 0 (must not overwrite fresh rotation)", got.n)
	}
	if err := pool.QueryRow(ctx, `SELECT ssh_key FROM cluster_clusters WHERE id = 'cl-race-fresh'`).Scan(&gotKey); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotKey, rotatedFresh) {
		t.Fatal("concurrently rotated fresh ssh_key was clobbered by reseal")
	}

	// 3. Concurrent rotation to ANOTHER stale ciphertext: CAS matches 0 rows,
	// reloads the new stale value, and reseals the NEW plaintext cleanly.
	plain3Old := []byte("cluster-3-old-key")
	plain3NewStale := []byte("cluster-3-rotated-stale-key")
	insertCluster("cl-race-stale", oldSigner.Seal(plain3Old))
	rotatedStale := oldSigner.Seal(plain3NewStale)

	tx2 := db.Begin(pool)
	defer tx2.Rollback(ctx)
	if err := tx2.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Exec(ctx, `UPDATE cluster_clusters SET ssh_key = $2 WHERE id = $1`, "cl-race-stale", rotatedStale); err != nil {
		t.Fatal(err)
	}

	resCh = make(chan res, 1)
	go func() {
		var n int
		err := db.In(ctx, pool, func(tx *db.Tx) error {
			var rerr error
			n, rerr = c.reseal(ctx, tx)
			return rerr
		})
		resCh <- res{n: n, err: err}
	}()

	waitBlockedOnPID(t, pool, holderPID)
	if err := tx2.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got = <-resCh
	if got.err != nil || got.n != 1 {
		t.Fatalf("reseal race stale = (%d, %v), want (1, nil)", got.n, got.err)
	}
	if err := pool.QueryRow(ctx, `SELECT ssh_key FROM cluster_clusters WHERE id = 'cl-race-stale'`).Scan(&gotKey); err != nil {
		t.Fatal(err)
	}
	if newSigner.Stale(gotKey) {
		t.Fatal("expected cl-race-stale ssh_key to be resealed")
	}
	opened, err = newSigner.Open(gotKey)
	if err != nil || !bytes.Equal(opened, plain3NewStale) {
		t.Fatalf("cl-race-stale opened = (%q, %v), want %q (not stale pre-rotation plaintext)", opened, err, plain3NewStale)
	}

	// 4. Concurrent delete: CAS matches 0 rows, GetClusterSSHKey returns ErrNoRows, reseal finishes cleanly.
	insertCluster("cl-race-del", oldSigner.Seal([]byte("cluster-4-key")))
	tx3 := db.Begin(pool)
	defer tx3.Rollback(ctx)
	if err := tx3.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx3.Exec(ctx, `DELETE FROM cluster_clusters WHERE id = 'cl-race-del'`); err != nil {
		t.Fatal(err)
	}

	resCh = make(chan res, 1)
	go func() {
		var n int
		err := db.In(ctx, pool, func(tx *db.Tx) error {
			var rerr error
			n, rerr = c.reseal(ctx, tx)
			return rerr
		})
		resCh <- res{n: n, err: err}
	}()

	waitBlockedOnPID(t, pool, holderPID)
	if err := tx3.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got = <-resCh
	if got.err != nil || got.n != 0 {
		t.Fatalf("reseal race delete = (%d, %v), want (0, nil)", got.n, got.err)
	}

	// 5. ListClustersForReseal returns deterministic ascending id order.
	insertCluster("cl-ord-z", newSigner.Seal([]byte("z")))
	insertCluster("cl-ord-a", newSigner.Seal([]byte("a")))
	insertCluster("cl-ord-m", newSigner.Seal([]byte("m")))
	listed, err := store.New(pool).ListClustersForReseal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(listed); i++ {
		if listed[i-1].ID > listed[i].ID {
			t.Fatalf("ListClustersForReseal not ordered by id: %q before %q", listed[i-1].ID, listed[i].ID)
		}
	}

	// 6. Retry cap: perpetual lost CAS races on a still-stale row terminate with an error
	// after resealMaxRetries instead of looping forever.
	insertCluster("cl-exhaust", oldSigner.Seal([]byte("always-stale")))
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION skip_exhaust_update() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.id = 'cl-exhaust' THEN
				RETURN NULL;
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER trg_skip_exhaust BEFORE UPDATE ON cluster_clusters
		FOR EACH ROW EXECUTE FUNCTION skip_exhaust_update();
	`); err != nil {
		t.Fatal(err)
	}
	err = db.In(ctx, pool, func(tx *db.Tx) error {
		_, rerr := c.reseal(ctx, tx)
		return rerr
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("reseal retry exhaustion = %v, want error containing 'exceeded'", err)
	}
}

func TestClusterCreatePostLockTOCTOUAndNameValidation(t *testing.T) {
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	c := &Clusters{d: &module.Deps{Settings: st}}

	// Control characters are rejected before touching the database.
	for _, bad := range []string{"bad\ncluster", "bad\rname", "bad\x00name", "bad\tname", "bad\x1b[31m", "bad\x7f"} {
		_, err := c.create(t.Context(), nil, &authz.Principal{ID: uuid.New()}, uuid.New(), ClusterCreate{Name: bad, Size: 2})
		var aerr *apierr.Error
		if !errors.As(err, &aerr) || aerr.Status != http.StatusUnprocessableEntity || aerr.Code != "invalid" {
			t.Fatalf("create(%q) = %v, want 422 invalid", bad, err)
		}
		_, err = c.update(t.Context(), nil, &authz.Principal{ID: uuid.New()}, store.ClusterCluster{Name: "ok"}, ClusterUpdate{Name: &bad})
		if !errors.As(err, &aerr) || aerr.Status != http.StatusUnprocessableEntity || aerr.Code != "invalid" {
			t.Fatalf("update(%q) = %v, want 422 invalid", bad, err)
		}
	}

	// Post-lock MayCreate TOCTOU: member demoted to viewer while blocked on c.teams.Lock.
	pool := openClusterTestPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		CREATE TABLE users (id uuid PRIMARY KEY);
		CREATE TABLE teams (
			id uuid PRIMARY KEY,
			name varchar(128) NOT NULL DEFAULT '',
			description text NOT NULL DEFAULT '',
			personal_user_id uuid,
			quota jsonb,
			credit_policy jsonb,
			status varchar(16) NOT NULL DEFAULT 'active',
			metered_at timestamptz NOT NULL DEFAULT now(),
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now(),
			credit_state varchar(16) NOT NULL DEFAULT 'ok',
			exhausted_at timestamptz,
			member_quota jsonb,
			plan_id uuid,
			balance_millis bigint NOT NULL DEFAULT 0,
			max_owned_teams integer,
			metered_idle boolean NOT NULL DEFAULT false,
			settled_at timestamptz
		);
		CREATE TABLE team_members (
			team_id uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
			user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			role varchar(16) NOT NULL,
			quota jsonb,
			joined_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (team_id, user_id)
		)`); err != nil {
		t.Fatal(err)
	}

	teamID, bobID := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, teamID, bobID); err != nil {
		t.Fatal(err)
	}

	bob := &authz.Principal{ID: bobID, Username: "bob"}
	c = &Clusters{d: &module.Deps{Pool: pool, Settings: st}, teams: &team.Teams{}}

	tx1 := db.Begin(pool)
	defer tx1.Rollback(ctx)
	var holderPID int
	if err := tx1.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx1, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Exec(ctx, `UPDATE team_members SET role = 'viewer' WHERE team_id = $1 AND user_id = $2`, teamID, bobID); err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := c.create(ctx, tx, bob, teamID, ClusterCreate{Name: "valid-cluster", Size: 2})
			return err
		})
	}()

	waitBlockedOnPID(t, pool, holderPID)
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	err := <-errCh
	var aerr *apierr.Error
	if !errors.As(err, &aerr) || aerr.Status != http.StatusForbidden {
		t.Fatalf("cluster create after concurrent demotion to viewer = %v, want 403 forbidden", err)
	}
}
