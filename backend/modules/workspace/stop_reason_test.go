package workspace

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func TestWorkspaceOutExposesStopReason(t *testing.T) {
	t.Parallel()

	ws := Workspace{
		Workspace: store.Workspace{
			ID:         "ws-reason",
			Name:       "dev",
			Desired:    "stopped",
			Phase:      "stopped",
			StopReason: ReasonIdle,
			Spec:       json.RawMessage(`{"name":"base","image":"ubuntu:24.04"}`),
		},
	}
	got, err := out(ws)
	if err != nil {
		t.Fatalf("out: %v", err)
	}
	if got.StopReason != ReasonIdle {
		t.Fatalf("WorkspaceOut.StopReason = %q, want %q", got.StopReason, ReasonIdle)
	}
}

func TestWorkspaceStopReasonPersistedAndClearedOnStart(t *testing.T) {
	pool, s, _ := setupWorkspaceLockDB(t)
	ctx := t.Context()

	userID, teamID, workerID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username) VALUES ($1, 'alice')`, userID); err != nil {
		t.Fatal(err)
	}
	quota, _ := json.Marshal(team.Quota{Workspaces: 5, CPUm: 4000, MemoryMB: 8192})
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id, name, quota, balance_millis) VALUES ($1, 'lab', $2, 0)`, teamID, quota); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner')`, teamID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id, name, seen_at) VALUES ($1, 'w1', now())`, workerID); err != nil {
		t.Fatal(err)
	}

	specJSON := `{"name":"base","image":"ubuntu:24.04","resources":{"cpu_m":1000,"memory_mb":1024}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, team_id, created_by, name, worker_id, spec, cpu_m, memory_mb, desired, phase, started_at, last_active_at, access_token, sidecar_token)
		VALUES ('ws-stop-reason', $1, $2, 'dev', $3, $4::jsonb, 1000, 1024, 'running', 'running', now(), now(), 'tok1', 'stok1')
	`, teamID, userID, workerID, specJSON); err != nil {
		t.Fatal(err)
	}
	alice := &authz.Principal{ID: userID, Username: "alice"}

	reasons := []string{
		ReasonIdle,
		ReasonCredit,
		ReasonVolumeLost,
		ReasonUnschedulable,
		ReasonDisconnected,
		ReasonMaxRuntime,
		"cluster",
		"",
	}
	for _, reason := range reasons {
		// Stop with reason and verify persisted in DB and mapped into WorkspaceOut.
		var stoppedOut WorkspaceOut
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			ws, err := s.Stop(ctx, tx, nil, "ws-stop-reason", reason)
			if err != nil {
				return err
			}
			stoppedOut, err = out(ws)
			return err
		}); err != nil {
			t.Fatalf("stop(reason=%q): %v", reason, err)
		}
		if stoppedOut.StopReason != reason {
			t.Fatalf("after stop(reason=%q): WorkspaceOut.StopReason = %q", reason, stoppedOut.StopReason)
		}
		var dbReason string
		if err := pool.QueryRow(ctx, `SELECT stop_reason FROM workspaces WHERE id = 'ws-stop-reason'`).Scan(&dbReason); err != nil {
			t.Fatal(err)
		}
		if dbReason != reason {
			t.Fatalf("after stop(reason=%q): DB stop_reason = %q", reason, dbReason)
		}

		// Simulate reconciler finalizing phase to stopped: stop_reason must remain intact.
		if _, err := pool.Exec(ctx, `UPDATE workspaces SET phase = 'stopped', status_message = '' WHERE id = 'ws-stop-reason'`); err != nil {
			t.Fatal(err)
		}
		var afterReconcile WorkspaceOut
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			ws, err := store.New(tx).GetWorkspace(ctx, "ws-stop-reason")
			if err != nil {
				return err
			}
			afterReconcile, err = out(ws)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if afterReconcile.StopReason != reason {
			t.Fatalf("after phase=stopped: StopReason = %q, want %q", afterReconcile.StopReason, reason)
		}

		// Start the workspace and verify stop_reason is cleared to "".
		var startedOut WorkspaceOut
		if err := db.In(ctx, pool, func(tx *db.Tx) error {
			ws, locked, err := s.maintainLocked(ctx, tx, alice, "ws-stop-reason")
			if err != nil {
				return err
			}
			ws, err = s.start(ctx, tx, alice, ws, &locked)
			if err != nil {
				return err
			}
			startedOut, err = out(ws)
			return err
		}); err != nil {
			t.Fatalf("start after stop(reason=%q): %v", reason, err)
		}
		if startedOut.StopReason != "" {
			t.Fatalf("after start: WorkspaceOut.StopReason = %q, want empty", startedOut.StopReason)
		}
		if err := pool.QueryRow(ctx, `SELECT stop_reason FROM workspaces WHERE id = 'ws-stop-reason'`).Scan(&dbReason); err != nil {
			t.Fatal(err)
		}
		if dbReason != "" {
			t.Fatalf("after start: DB stop_reason = %q, want empty", dbReason)
		}
	}
}
