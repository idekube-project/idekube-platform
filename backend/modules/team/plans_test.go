package team

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

func TestPlanCacheKeepsTransactionReadsPrivate(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	base, _ := openTestPool(t)
	cfg := base.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE users (id uuid PRIMARY KEY);
		CREATE TABLE teams (id uuid PRIMARY KEY);
		CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN NEW.updated_at := now(); RETURN NEW; END;
		$$;
	`); err != nil {
		t.Fatal(err)
	}
	execMigration(t, pool, "00005_plans.sql")
	execMigration(t, pool, "00007_max_owned_teams.sql")
	row, err := store.New(pool).CreatePlan(t.Context(), store.CreatePlanParams{Name: "committed"})
	if err != nil {
		t.Fatal(err)
	}
	teams := &Teams{d: &module.Deps{Pool: pool}}

	for _, name := range []string{"cold", "warm"} {
		t.Run(name, func(t *testing.T) {
			tx := db.Begin(pool)
			defer tx.Rollback(t.Context())
			if _, err := tx.Exec(t.Context(), `UPDATE team_plans SET name = 'uncommitted' WHERE id = $1`, row.ID); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			book, err := teams.plans(ctx, tx)
			if err != nil {
				t.Fatalf("read plans with the only connection held by the transaction: %v", err)
			}
			if plan := book.byID[row.ID]; plan == nil || plan.Name != "uncommitted" {
				t.Fatalf("transaction did not read its own changes: %v", plan)
			}
			tx.Rollback(t.Context())
			book, err = teams.plans(ctx, pool)
			if err != nil {
				t.Fatal(err)
			}
			if plan := book.byID[row.ID]; plan == nil || plan.Name != "committed" {
				t.Fatalf("uncommitted plans escaped into the shared cache: %v", plan)
			}
		})
	}
}

func TestPlanCacheTransactionDoesNotJoinPoolLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	base, _ := openTestPool(t)
	cfg := base.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx := db.Begin(pool)
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	teams := &Teams{d: &module.Deps{Pool: pool}}
	started := make(chan struct{})
	teams.planCache.load = func(ctx context.Context, q db.DBTX) ([]store.TeamPlan, error) {
		if q == pool {
			close(started)
		}
		var n int
		err := q.QueryRow(ctx, "SELECT 1").Scan(&n)
		return nil, err
	}
	done := make(chan error, 1)
	go func() {
		_, err := teams.plans(t.Context(), pool)
		done <- err
	}()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, readErr := teams.plans(ctx, tx)
	tx.Rollback(t.Context())
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatalf("transaction waited for a cache load needing its connection: %v", readErr)
	}
}
