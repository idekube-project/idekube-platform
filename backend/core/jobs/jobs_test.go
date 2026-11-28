package jobs_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

func openIsolatedSchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := os.Getenv("IDEKUBE_TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := fmt.Sprintf("jobs_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create schema: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = admin.Exec(dctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		dcancel()
		admin.Close()
	})
	if err := migrations.Up(ctx, pool); err != nil {
		t.Fatalf("migrations.Up: %v", err)
	}
	return pool
}

func TestPriorityOrderingAndBatchedPrune(t *testing.T) {
	pool := openIsolatedSchema(t)
	store := settings.NewStore(pool, "")
	if err := store.Register(jobs.Section); err != nil {
		t.Fatal(err)
	}
	r := jobs.New(pool, store, apierr.NewErrors(), "test-worker")
	noop := func(context.Context, *jobs.Job) error { return nil }
	r.Register(jobs.Kind{Name: "bulk.low", Priority: jobs.PriorityLow, Run: noop})
	r.Register(jobs.Kind{Name: "std.default", Priority: jobs.PriorityDefault, Run: noop})
	r.Register(jobs.Kind{Name: "mail.high", Priority: jobs.PriorityHigh, Run: noop})
	r.Register(jobs.Kind{Name: "billing.crit", Priority: jobs.PriorityCritical, Run: noop})

	// Enqueue low-priority earlier than high-priority to verify priority beats run_at.
	now := time.Now().Add(-time.Minute)
	overrideHigh := jobs.PriorityHigh
	err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		if _, err := r.Enqueue(t.Context(), tx, "bulk.low", nil, jobs.Options{RunAt: now.Add(-10 * time.Second)}); err != nil {
			return err
		}
		if _, err := r.Enqueue(t.Context(), tx, "std.default", nil, jobs.Options{RunAt: now.Add(-5 * time.Second)}); err != nil {
			return err
		}
		if _, err := r.Enqueue(t.Context(), tx, "std.default", nil, jobs.Options{Key: "boosted", RunAt: now, Priority: &overrideHigh}); err != nil {
			return err
		}
		if _, err := r.Enqueue(t.Context(), tx, "mail.high", nil, jobs.Options{RunAt: now.Add(time.Second)}); err != nil {
			return err
		}
		if _, err := r.Enqueue(t.Context(), tx, "billing.crit", nil, jobs.Options{RunAt: now.Add(2 * time.Second)}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Claim one by one to observe exact priority order.
	var order []string
	for range 5 {
		claimed, err := r.Claim(t.Context(), 1)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("Claim = (%v, %v)", claimed, err)
		}
		order = append(order, claimed[0].Kind)
		if err := r.Record(t.Context(), claimed[0], nil); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"billing.crit", "std.default", "mail.high", "std.default", "bulk.low"}
	if !slices.Equal(order, want) {
		t.Fatalf("claim order = %v, want %v", order, want)
	}

	// Age finished jobs past retention and verify batched Prune removes them and reports count.
	if _, err := pool.Exec(t.Context(), "UPDATE jobs SET finished_at = now() - interval '30 days'"); err != nil {
		t.Fatal(err)
	}
	job := &jobs.Job{}
	if err := r.Prune(t.Context(), job); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	res, ok := job.Result.(map[string]int64)
	if !ok || res["deleted"] != 5 {
		t.Fatalf("Prune result = %#v, want deleted=5", job.Result)
	}
	var remaining int64
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM jobs").Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("remaining jobs = %d, want 0", remaining)
	}
}

func TestRunWhenInactivePreservesCleanupAndGCJobs(t *testing.T) {
	pool := openIsolatedSchema(t)
	st := settings.NewStore(pool, "")
	if err := st.Register(jobs.Section); err != nil {
		t.Fatal(err)
	}
	r := jobs.New(pool, st, apierr.NewErrors(), "test-worker")

	var ranNormal, ranCleanup, ranGC int
	r.Register(jobs.Kind{Name: "plug.work", Run: func(context.Context, *jobs.Job) error { ranNormal++; return nil }})
	r.Register(jobs.Kind{Name: "plug.cleanup", RunWhenInactive: true, Run: func(context.Context, *jobs.Job) error { ranCleanup++; return nil }})
	r.Register(jobs.Kind{Name: "plug.gc", Every: time.Hour, RunWhenInactive: true, Run: func(context.Context, *jobs.Job) error { ranGC++; return nil }})

	active := true
	r.Active = func(kind string) bool { return active }

	var normalID, cleanupID int64
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		if normalID, err = r.Enqueue(t.Context(), tx, "plug.work", nil, jobs.Options{}); err != nil {
			return err
		}
		cleanupID, err = r.Enqueue(t.Context(), tx, "plug.cleanup", nil, jobs.Options{})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate plugin being disabled right after enqueueing cleanup work.
	active = false
	if err := r.Schedule(t.Context()); err != nil {
		t.Fatalf("Schedule while inactive: %v", err)
	}

	var normalStatus, cleanupStatus string
	if err := pool.QueryRow(t.Context(), "SELECT status FROM jobs WHERE id = $1", normalID).Scan(&normalStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), "SELECT status FROM jobs WHERE id = $1", cleanupID).Scan(&cleanupStatus); err != nil {
		t.Fatal(err)
	}
	if normalStatus != "failed" {
		t.Fatalf("normal plugin job status after disable = %q, want failed", normalStatus)
	}
	if cleanupStatus != "queued" {
		t.Fatalf("RunWhenInactive cleanup job status after disable = %q, want queued", cleanupStatus)
	}

	// Both the queued cleanup job and the scheduled GC job must claim and succeed while inactive.
	n, err := r.RunOnce(t.Context())
	if err != nil {
		t.Fatalf("RunOnce while inactive: %v", err)
	}
	if n != 2 || ranNormal != 0 || ranCleanup != 1 || ranGC != 1 {
		t.Fatalf("runs while inactive: claimed=%d normal=%d cleanup=%d gc=%d, want 2/0/1/1", n, ranNormal, ranCleanup, ranGC)
	}
	if err := pool.QueryRow(t.Context(), "SELECT status FROM jobs WHERE id = $1", cleanupID).Scan(&cleanupStatus); err != nil {
		t.Fatal(err)
	}
	if cleanupStatus != "succeeded" {
		t.Fatalf("cleanup job final status = %q, want succeeded", cleanupStatus)
	}
}
