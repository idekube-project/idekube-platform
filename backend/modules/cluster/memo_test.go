package cluster

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
)

type countingDBTX struct {
	db.DBTX
	queries atomic.Int32
}

func (c *countingDBTX) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.queries.Add(1)
	return c.DBTX.Query(ctx, sql, args...)
}

func (c *countingDBTX) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return c.DBTX.Exec(ctx, sql, args...)
}

func TestMembershipMemoizedWithinWorkspaceReconcile(t *testing.T) {
	pool := openClusterTestPool(t)
	ctx := t.Context()

	if _, err := pool.Exec(ctx, `
		CREATE TABLE users (id uuid PRIMARY KEY);
		CREATE TABLE teams (id uuid PRIMARY KEY);
		CREATE TABLE workers (id uuid PRIMARY KEY);
		CREATE TABLE volumes (id varchar(16) PRIMARY KEY);
		CREATE TABLE workspaces (id varchar(16) PRIMARY KEY);
	`); err != nil {
		t.Fatal(err)
	}
	raw, err := migrations.ReadFile("migrations/00001_cluster.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatal(err)
	}

	teamID, workerID := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO teams (id) VALUES ($1)`, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workers (id) VALUES ($1)`, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id) VALUES ('ws-0'), ('ws-1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO cluster_clusters (id, team_id, name, size, worker_id, ssh_key, ssh_public)
		VALUES ('cl-1', $1, 'mpi', 2, $2, '\x01'::bytea, 'ssh-ed25519 AAAA test')
	`, teamID, workerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO cluster_members (cluster_id, workspace_id, rank)
		VALUES ('cl-1', 'ws-0', 0), ('cl-1', 'ws-1', 1)
	`); err != nil {
		t.Fatal(err)
	}

	counted := &countingDBTX{DBTX: pool}
	c := &Clusters{}
	seen := workspace.Seen{ID: "ws-0", Team: teamID}

	// Within one workspace.WithMemo scope, peers() + spec() share a single MembershipOf query.
	memoCtx := workspace.WithMemo(ctx)
	peers, err := c.peers(memoCtx, counted, seen)
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	if len(peers) != 2 {
		t.Fatalf("peers = %v, want 2 nodes", peers)
	}
	spec := &workerv1.WorkspaceSpec{}
	if err := c.spec(memoCtx, counted, seen, spec); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Gang == nil || spec.Gang.Name != "cl-1" || spec.Gang.Size != 2 || spec.Gang.Rank != 0 {
		t.Fatalf("spec.Gang = %+v, want cl-1 size=2 rank=0", spec.Gang)
	}
	if got := counted.queries.Load(); got != 1 {
		t.Fatalf("MembershipOf executed %d times across peers+spec inside WithMemo, want 1", got)
	}

	// Outside WithMemo, every call reads committed primary state directly (zero cross-request caching).
	if _, err := c.peers(ctx, counted, seen); err != nil {
		t.Fatal(err)
	}
	if got := counted.queries.Load(); got != 2 {
		t.Fatalf("MembershipOf outside WithMemo queries = %d, want 2", got)
	}
}
