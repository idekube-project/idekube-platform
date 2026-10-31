package db_test

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

func openPool(t *testing.T, dsn string, session db.SessionConfig, hooks ...db.ConnectHook) (*db.DB, *prometheus.Registry) {
	t.Helper()
	registry := prometheus.NewRegistry()
	pool, err := db.Open(context.Background(), dsn, session, registry, hooks...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool, registry
}

func mustExec(t *testing.T, runner db.TxRunner, sql string, args ...any) {
	t.Helper()
	err := runner.InTx(context.Background(), db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func queryString(t *testing.T, runner db.TxRunner, sql string, args ...any) string {
	t.Helper()
	var out string
	err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&out)
	})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func sessionTimeoutCount(t *testing.T, registry *prometheus.Registry, kind db.SessionTimeoutKind) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != "idekube_db_session_timeouts_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "kind" && label.GetValue() == string(kind) {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	t.Fatalf("idekube_db_session_timeouts_total{kind=%q} is not exported", kind)
	return 0
}
