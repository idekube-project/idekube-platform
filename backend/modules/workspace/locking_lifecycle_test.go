package workspace

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	coremigrations "github.com/idekube-project/idekube-platform/backend/migrations"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func setupWorkspaceLockDB(t *testing.T) (*pgxpool.Pool, *Workspaces, *team.Teams) {
	t.Helper()
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "ws_lock_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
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

	ctx := t.Context()
	st := settings.NewStore(pool, "")
	ev := events.New(nil)
	aud := audit.New(ev)
	own := &ownership.Registry{}
	deps := &module.Deps{
		Pool:      pool,
		Signer:    security.NewSigner("test-secret"),
		Settings:  st,
		Events:    ev,
		Audit:     aud,
		Ownership: own,
		Plugins:   plugin.New(st),
		Metrics:   prometheus.NewRegistry(),
	}
	u := user.New(deps)
	tm := team.New(deps, u)
	wk := workers.New(deps)
	tmpl := template.New(deps, tm, wk)
	vol := storage.New(deps, tm, wk)
	ws := New(deps, tm, vol, wk)

	mods := []*module.Module{wk.Module(), u.Module(), tm.Module(), tmpl.Module(), ws.Module(), vol.Module()}
	for _, m := range mods {
		for _, entry := range m.Settings {
			if err := st.Register(entry); err != nil {
				t.Fatal(err)
			}
		}
		if err := ev.Declare(m.Name, m.Actions, m.Events); err != nil {
			t.Fatal(err)
		}
	}
	sets := make([]coremigrations.Set, 0, len(mods))
	for _, m := range mods {
		if m.Migrations != nil {
			sets = append(sets, coremigrations.Set{Name: m.Name, FS: m.Migrations})
		}
	}
	if err := coremigrations.Up(ctx, pool, sets...); err != nil {
		t.Fatalf("migrations.Up: %v", err)
	}
	return pool, ws, tm
}

func waitWSBlockedOnPID(t *testing.T, pool *pgxpool.Pool, holderPID int) {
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

func TestValidateNameControlCharacters(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"ws\x00null", "ws\ttab", "ws\nProxyCommand sh", "ws\rcr",
		"ws\x1b[31mred", "ws\x7fdel", "ws\u0085nel", "ws\u009bcsi",
	} {
		err := ValidateName(bad)
		var aerr *apierr.Error
		if !errors.As(err, &aerr) || aerr.Status != http.StatusUnprocessableEntity || aerr.Code != "invalid" {
			t.Fatalf("ValidateName(%q) = %v, want 422 invalid", bad, err)
		}
	}
	for _, ok := range []string{"dev-ws 01", "工作空间", "espace de travail", "a_b.c:d/e"} {
		if err := ValidateName(ok); err != nil {
			t.Fatalf("ValidateName(%q) unexpected error: %v", ok, err)
		}
	}

	s := &Workspaces{}
	bad := "evil\nname"
	actor := &authz.Principal{ID: uuid.New()}
	for _, err := range []error{
		func() error {
			_, e := s.create(t.Context(), nil, actor, uuid.New(), WorkspaceCreate{Name: bad})
			return e
		}(),
		func() error {
			_, e := s.createFrom(t.Context(), nil, actor, uuid.New(), template.Published{}, WorkspaceCreate{Name: bad})
			return e
		}(),
		func() error {
			_, e := s.CreateLike(t.Context(), nil, actor, "ws-1", WorkspaceCreate{Name: bad})
			return e
		}(),
		func() error {
			_, e := s.update(t.Context(), nil, actor, Workspace{}, nil, WorkspaceUpdate{Name: &bad})
			return e
		}(),
	} {
		var aerr *apierr.Error
		if !errors.As(err, &aerr) || aerr.Status != http.StatusUnprocessableEntity || aerr.Code != "invalid" {
			t.Fatalf("control-char name error = %v, want 422 invalid", err)
		}
	}
}

func TestWorkspaceCredentialsUpgradeAndRotation(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		INSERT INTO teams (id, name) VALUES (gen_random_uuid(), 'team');
		INSERT INTO workers (id, name) VALUES (gen_random_uuid(), 'worker');
		INSERT INTO workspaces (id, team_id, name, worker_id, spec, cpu_m, memory_mb, desired, phase, access_token, sidecar_token)
		SELECT 'legacy', t.id, 'test', w.id, '{}', 500, 1024, 'running', 'running', 'old-a', 'old-b'
		FROM teams t, workers w WHERE t.name = 'team' AND w.name = 'worker'`); err != nil {
		t.Fatal(err)
	}
	read := func(want workspaceTokens) store.Workspace {
		t.Helper()
		row, err := store.New(pool).GetWorkspace(ctx, "legacy")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.tokens(row.Workspace); err != nil || got != want {
			t.Fatalf("bad credentials after migration: %v", err)
		}
		return row.Workspace
	}
	rotate := func(want int) {
		t.Helper()
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			n, err := s.resealTokens(ctx, tx)
			if n != want {
				t.Errorf("resealed %d rows, want %d", n, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	pair := workspaceTokens{Access: "old-a", Sidecar: "old-b"}
	read(pair)
	rotate(1)
	old := read(pair)
	if old.AccessToken != "" || old.SidecarToken != "" || len(old.SealedTokens) == 0 {
		t.Fatal("legacy credentials were retained")
	}
	s.d.Signer = security.NewSigner("new-secret", "test-secret")
	rotate(1)
	rotate(0)
	s.d.Signer = security.NewSigner("new-secret")
	read(pair)
	if _, err := pool.Exec(ctx, "UPDATE workspaces SET access_token='new-a',sidecar_token='new-b' WHERE id='legacy'"); err != nil {
		t.Fatal(err)
	}
	n, err := store.New(pool).ResealWorkspaceTokens(ctx, store.ResealWorkspaceTokensParams{ID: "legacy", Previous: old.SealedTokens, SealedTokens: old.SealedTokens})
	if err != nil || n != 0 {
		t.Fatalf("stale reseal wrote %d rows: %v", n, err)
	}
	rotate(1)
	read(workspaceTokens{Access: "new-a", Sidecar: "new-b"})
}

func TestWorkspaceRestartPreservesStartedAtAndChecksAdmit(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	q2000, _ := json.Marshal(team.Quota{Workspaces: 5, CPUm: 2000, MemoryMB: 4096})
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name, quota, balance_millis) VALUES ($1, 'lab', $2, 0)`, teamID, q2000); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner')`, teamID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}

	origStarted := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Microsecond)
	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":2000,"memory_mb":4096}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, started_at, last_active_at, access_token, sidecar_token)
		VALUES ('ws-restart', $1, $2, 'dev', $3, $4::jsonb, 2000, 4096, 'running', 'running', $5, now(), 'tok1', 'stok1')
	`, teamID, userID, workerID, specJSON, origStarted); err != nil {
		t.Fatal(err)
	}
	alice := &authz.Principal{ID: userID, Username: "alice"}

	// 1. Restart at 100% of valid quota succeeds (no double-count) and preserves StartedAt.
	var restarted Workspace
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		ws, locked, err := s.maintainLocked(ctx, tx, alice, "ws-restart")
		if err != nil {
			return err
		}
		restarted, err = s.restart(ctx, tx, alice, ws, &locked)
		return err
	}); err != nil {
		t.Fatalf("restart at 100%% quota: %v", err)
	}
	if restarted.Workspace.StartedAt == nil || !restarted.Workspace.StartedAt.Equal(origStarted) {
		t.Fatalf("restart reset StartedAt: got %v, want preserved %v", restarted.Workspace.StartedAt, origStarted)
	}

	// 2. Temporary quota override expires (team quota lowered to 1000m CPU): restart MUST fail 422 quota_exceeded.cpu_m.
	q1000, _ := json.Marshal(team.Quota{Workspaces: 5, CPUm: 1000, MemoryMB: 4096})
	if _, err := pool.Exec(ctx, `UPDATE teams SET quota = $2 WHERE id = $1`, teamID, q1000); err != nil {
		t.Fatal(err)
	}
	err := db.In(ctx, pool, func(tx *db.Tx) error {
		ws, locked, err := s.maintainLocked(ctx, tx, alice, "ws-restart")
		if err != nil {
			return err
		}
		_, err = s.restart(ctx, tx, alice, ws, &locked)
		return err
	})
	var aerr *apierr.Error
	if !errors.As(err, &aerr) || aerr.Code != "quota_exceeded.cpu_m" {
		t.Fatalf("restart over tightened quota = %v, want quota_exceeded.cpu_m", err)
	}

	// 3. Restore quota, enable billing with 0 credits and positive cpu rate -> restart MUST fail 402 insufficient_credit.
	if _, err := pool.Exec(ctx, `UPDATE teams SET quota = $2, balance_millis = 0, credit_state = 'exhausted' WHERE id = $1`, teamID, q2000); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := s.d.Settings.Update(ctx, tx, team.BillingSection.Name(), settings.Doc{
			"enforce": true,
			"prices":  map[string]any{"cpu_core": 1.0},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	err = db.In(ctx, pool, func(tx *db.Tx) error {
		ws, locked, err := s.maintainLocked(ctx, tx, alice, "ws-restart")
		if err != nil {
			return err
		}
		_, err = s.restart(ctx, tx, alice, ws, &locked)
		return err
	})
	if !errors.As(err, &aerr) || aerr.Status != http.StatusPaymentRequired || aerr.Code != "insufficient_credit" {
		t.Fatalf("restart with exhausted credits = %v, want 402 insufficient_credit", err)
	}
}

func TestWorkspaceDrainDoesNotResurrectConcurrentDelete(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name) VALUES ($1, 'w1')`, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, access_token, sidecar_token)
		VALUES
			('ws-deleting', $1, $2, 'del-me', $3, '{}'::jsonb, 1000, 1024, 'running', 'running', 't1', 's1'),
			('ws-normal',   $1, $2, 'stay',   $3, '{}'::jsonb, 1000, 1024, 'running', 'running', 't2', 's2')
	`, teamID, userID, workerID); err != nil {
		t.Fatal(err)
	}

	// 1. Concurrent soft-delete holds row lock on ws-deleting while drain runs:
	// drain uses FOR UPDATE SKIP LOCKED, stops ws-normal cleanly, and does NOT block or resurrect ws-deleting.
	txDel := db.Begin(pool)
	defer txDel.Rollback(ctx)
	if _, err := store.New(txDel).LockWorkspace(ctx, "ws-deleting"); err != nil {
		t.Fatal(err)
	}
	if _, err := txDel.Exec(ctx, `UPDATE workspaces SET deleted_at = now(), desired = 'stopped', phase = 'deleting' WHERE id = 'ws-deleting'`); err != nil {
		t.Fatal(err)
	}

	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := s.drain(ctx, tx, workerID)
		return err
	}); err != nil {
		t.Fatalf("drain with concurrent delete: %v", err)
	}
	if err := txDel.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var deletedAt *time.Time
	var phase string
	if err := pool.QueryRow(ctx, `SELECT deleted_at, phase FROM workspaces WHERE id = 'ws-deleting'`).Scan(&deletedAt, &phase); err != nil {
		t.Fatal(err)
	}
	if deletedAt == nil || phase != "deleting" {
		t.Fatalf("ws-deleting was resurrected: deleted_at=%v phase=%q", deletedAt, phase)
	}
	var normalDesired, normalPhase, normalStopReason string
	var normalDeleted *time.Time
	if err := pool.QueryRow(ctx, `SELECT desired, phase, stop_reason, deleted_at FROM workspaces WHERE id = 'ws-normal'`).Scan(&normalDesired, &normalPhase, &normalStopReason, &normalDeleted); err != nil {
		t.Fatal(err)
	}
	if normalDesired != "stopped" || normalPhase != "stopping" || normalStopReason != ReasonWorkerDrain || normalDeleted != nil {
		t.Fatalf("ws-normal after drain = (%q, %q, stop_reason=%q, deleted=%v), want (stopped, stopping, %q, nil)", normalDesired, normalPhase, normalStopReason, normalDeleted, ReasonWorkerDrain)
	}
	var auditReason string
	if err := pool.QueryRow(ctx, `SELECT detail->>'reason' FROM audit_logs WHERE action = 'workspace.stop' AND target = 'ws-normal'`).Scan(&auditReason); err != nil || auditReason != ReasonWorkerDrain {
		t.Fatalf("ws-normal drain audit reason = (%q, %v), want %q", auditReason, err, ReasonWorkerDrain)
	}

	// 2. Direct SQL guard: StopDrainingWorkspace returns ErrNoRows when deleted_at IS NOT NULL.
	if _, err := store.New(pool).StopDrainingWorkspace(ctx, store.StopDrainingWorkspaceParams{
		ID: "ws-deleting", StopReason: ReasonWorkerDrain,
	}); !db.IsNotFound(err) {
		t.Fatalf("StopDrainingWorkspace on soft-deleted row = %v, want ErrNoRows", err)
	}
}

func TestWorkspaceCreateCreateLikeAndSetIdlePostLockTOCTOU(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	bobID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'bob')`, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name) VALUES ($1, 'lab')`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, teamID, bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name) VALUES ($1, 'w1')`, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, access_token, sidecar_token)
		VALUES ('ws-src', $1, $2, 'src', $3, '{"name":"base","image":"ubuntu"}'::jsonb, 1000, 1024, 'stopped', 'stopped', 't', 's')
	`, teamID, bobID, workerID); err != nil {
		t.Fatal(err)
	}
	bob := &authz.Principal{ID: bobID, Username: "bob"}

	// 1. setIdle post-lock TOCTOU: bob (admin) demoted to member while waiting on teams.Lock -> 403.
	tx1 := db.Begin(pool)
	defer tx1.Rollback(ctx)
	var holderPID int
	if err := tx1.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := team.Lock(ctx, tx1, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx1.Exec(ctx, `UPDATE team_members SET role = 'member' WHERE team_id = $1 AND user_id = $2`, teamID, bobID); err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			_, err := s.setIdle(ctx, tx, bob, teamID, IdleLimits{IdleTimeoutS: new(int32(600))})
			return err
		})
	}()
	waitWSBlockedOnPID(t, pool, holderPID)
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var aerr *apierr.Error
	if err := <-errCh; !errors.As(err, &aerr) || aerr.Status != http.StatusForbidden {
		t.Fatalf("setIdle after concurrent demotion = %v, want 403", err)
	}

	// 2. create / createFrom / CreateLike post-lock MayCreate TOCTOU: bob (member) demoted to viewer -> 403,
	// AND CreateLike locks team BEFORE workspace (no deadlock when holder locks team then workspace).
	for _, tc := range []struct {
		name string
		call func(tx *db.Tx) error
	}{
		{"create", func(tx *db.Tx) error {
			_, err := s.create(ctx, tx, bob, teamID, WorkspaceCreate{Name: "new-ws"})
			return err
		}},
		{"createFrom", func(tx *db.Tx) error {
			_, err := s.createFrom(ctx, tx, bob, teamID, template.Published{}, WorkspaceCreate{Name: "new-ws"})
			return err
		}},
		{"CreateLike", func(tx *db.Tx) error {
			_, err := s.CreateLike(ctx, tx, bob, "ws-src", WorkspaceCreate{Name: "clone-ws"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, `UPDATE team_members SET role = 'member' WHERE team_id = $1 AND user_id = $2`, teamID, bobID); err != nil {
				t.Fatal(err)
			}
			tx := db.Begin(pool)
			defer tx.Rollback(ctx)
			var pid int
			if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if _, err := team.Lock(ctx, tx, teamID); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `UPDATE team_members SET role = 'viewer' WHERE team_id = $1 AND user_id = $2`, teamID, bobID); err != nil {
				t.Fatal(err)
			}
			ch := make(chan error, 1)
			go func() {
				ch <- db.In(ctx, pool, tc.call)
			}()
			waitWSBlockedOnPID(t, pool, pid)
			// For CreateLike: verify holder can also lock ws-src after holding team lock without deadlocking!
			if tc.name == "CreateLike" {
				if _, err := store.New(tx).LockWorkspace(ctx, "ws-src"); err != nil {
					t.Fatalf("LockWorkspace under team lock failed (lock inversion!): %v", err)
				}
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			err := <-ch
			var ae *apierr.Error
			if !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
				t.Fatalf("%s after demotion to viewer = %v, want 403", tc.name, err)
			}
		})
	}
}
