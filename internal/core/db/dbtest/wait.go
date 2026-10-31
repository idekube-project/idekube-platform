package dbtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

const (
	// waitTimeout bounds each wait; generous because only failure detection depends on it.
	waitTimeout  = 30 * time.Second
	pollInterval = 10 * time.Millisecond
)

// Eventually calls read until done accepts its result and returns that result. It fails the test with the last result
// once the wait bound passes. read runs on the test goroutine and may fail the test itself.
func Eventually[T any](t testing.TB, what string, read func() T, done func(T) bool) T {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		got := read()
		if done(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("dbtest: timed out after %s waiting for %s; last observed %+v", waitTimeout, what, got)
		}
		time.Sleep(pollInterval)
	}
}

// WaitWatermarkPast waits until the commit watermark passes txid, so readers below the watermark see every row that
// transaction wrote. The watermark is instance-wide: transactions in any database of the server hold it back.
func WaitWatermarkPast(t testing.TB, runner db.TxRunner, txid uint64) {
	t.Helper()
	Eventually(t, fmt.Sprintf("the commit watermark to pass transaction %d", txid), func() uint64 {
		var watermark uint64
		err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
			return tx.QueryRow(ctx, "SELECT pg_snapshot_xmin(pg_current_snapshot())").Scan(&watermark)
		})
		if err != nil {
			t.Fatalf("dbtest: read the commit watermark: %v", err)
		}
		return watermark
	}, func(watermark uint64) bool { return watermark > txid })
}

// WaitOutboxVisible waits until outbox readers see every outbox row committed so far.
func WaitOutboxVisible(t testing.TB, runner db.TxRunner) {
	t.Helper()
	var newest *uint64
	err := runner.InTx(context.Background(), db.TxOptions{ReadOnly: true}, func(ctx context.Context, tx db.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT (SELECT txid FROM outbox WHERE generation = idk_db_generation() ORDER BY txid DESC LIMIT 1)`).Scan(&newest)
	})
	if err != nil {
		t.Fatalf("dbtest: read the newest outbox transaction: %v", err)
	}
	if newest != nil {
		WaitWatermarkPast(t, runner, *newest)
	}
}
