package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type OutboxCleanupConfig struct {
	// BatchSize bounds the rows one cleanup transaction deletes.
	BatchSize int
	// RetentionFloor keeps recent rows so broadcast readers can resume after an ordinary disconnect.
	RetentionFloor time.Duration
}

type OutboxCleanupResult struct {
	Deleted int64
	// Batches counts the transactions that deleted at least one row.
	Batches int
	// NoDurableConsumer reports a round that deleted nothing because outbox_cursors is empty.
	NoDurableConsumer bool
}

// OutboxCleaner deletes outbox rows every durable cursor has passed. Only the global lease holder runs it.
type OutboxCleaner struct {
	runner            TxRunner
	config            OutboxCleanupConfig
	deleted           prometheus.Counter
	noDurableConsumer prometheus.Gauge
}

func NewOutboxCleaner(runner TxRunner, config OutboxCleanupConfig, registerer prometheus.Registerer) (*OutboxCleaner, error) {
	if runner == nil {
		return nil, errors.New("db: outbox cleaner needs a TxRunner")
	}
	if config.BatchSize < 1 {
		return nil, fmt.Errorf("db: outbox cleanupBatchSize %d must be at least 1", config.BatchSize)
	}
	if config.RetentionFloor < 0 {
		return nil, fmt.Errorf("db: outbox retentionFloor %s must not be negative", config.RetentionFloor)
	}
	deleted, err := registerCollector(registerer, prometheus.NewCounter(counterOpts("outbox_cleanup_deleted_total",
		"Outbox rows deleted by cleanup.")))
	if err != nil {
		return nil, err
	}
	noDurableConsumer, err := newNoDurableConsumerGauge(registerer)
	if err != nil {
		return nil, err
	}
	return &OutboxCleaner{runner: runner, config: config, deleted: deleted, noDurableConsumer: noDurableConsumer}, nil
}

// Cleanup runs one round. A cursor ahead of the transaction counter fails the round with ErrPositionAhead before anything
// is deleted: its position cannot be trusted as a boundary.
func (c *OutboxCleaner) Cleanup(ctx context.Context) (OutboxCleanupResult, error) {
	boundary, found, err := c.boundary(ctx)
	if err != nil {
		return OutboxCleanupResult{}, err
	}
	if !found {
		c.noDurableConsumer.Set(1)
		return OutboxCleanupResult{NoDurableConsumer: true}, nil
	}
	c.noDurableConsumer.Set(0)
	var result OutboxCleanupResult
	for {
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("db: outbox cleanup interrupted: %w", err)
		}
		n, err := c.deleteBatch(ctx, boundary)
		if err != nil {
			return result, err
		}
		if n == 0 {
			return result, nil
		}
		result.Deleted += n
		result.Batches++
		c.deleted.Add(float64(n))
	}
}

// boundary is the slowest durable cursor. Cursors only move forward and new ones start at the watermark, so a boundary
// read once stays safe for the whole round.
func (c *OutboxCleaner) boundary(ctx context.Context) (OutboxPosition, bool, error) {
	var boundary OutboxPosition
	found := false
	err := c.runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		head, err := readHead(ctx, tx)
		if err != nil {
			return err
		}
		var ahead string
		err = tx.QueryRow(ctx, `
			SELECT consumer FROM outbox_cursors
			 WHERE last_generation > $1 OR (last_generation = $1 AND last_txid >= $2)
			 ORDER BY consumer LIMIT 1`, *head.generation, head.nextTxID).Scan(&ahead)
		switch {
		case err == nil:
			return fmt.Errorf("db: outbox cleanup skipped: cursor %q is ahead of generation %d: %w", ahead, *head.generation, ErrPositionAhead)
		case !errors.Is(err, ErrNotFound):
			return fmt.Errorf("db: check outbox cursors: %w", err)
		}
		err = tx.QueryRow(ctx, `
			SELECT last_generation, last_txid, last_id FROM outbox_cursors
			 ORDER BY last_generation, last_txid, last_id LIMIT 1`).Scan(&boundary.Generation, &boundary.TxID, &boundary.ID)
		switch {
		case err == nil:
			found = true
			return nil
		case errors.Is(err, ErrNotFound):
			return nil
		}
		return fmt.Errorf("db: read slowest outbox cursor: %w", err)
	})
	return boundary, found, err
}

func (c *OutboxCleaner) deleteBatch(ctx context.Context, boundary OutboxPosition) (int64, error) {
	var n int64
	err := c.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		var last OutboxPosition
		var lastGeneration *int64
		var lastTxID *uint64
		var lastID *string
		err := tx.QueryRow(ctx, `
			WITH deleted AS (
			  DELETE FROM outbox WHERE id IN (
			    SELECT id FROM outbox
			     WHERE (generation, txid, id) <= ($1::bigint, $2::xid8, $3::text)
			       AND created_at < now() - $4::bigint * interval '1 microsecond'
			     ORDER BY generation, txid, id LIMIT $5)
			  RETURNING generation, txid, id
			), newest AS (
			  SELECT generation, txid, id FROM deleted ORDER BY generation DESC, txid DESC, id DESC LIMIT 1
			)
			SELECT (SELECT count(*) FROM deleted), newest.generation, newest.txid, newest.id
			  FROM (SELECT 1) AS one LEFT JOIN newest ON true`,
			boundary.Generation, boundary.TxID, boundary.ID, c.config.RetentionFloor.Microseconds(), c.config.BatchSize).
			Scan(&n, &lastGeneration, &lastTxID, &lastID)
		if err != nil {
			return fmt.Errorf("db: delete outbox rows: %w", err)
		}
		if n == 0 {
			return nil
		}
		last = OutboxPosition{Generation: *lastGeneration, TxID: *lastTxID, ID: *lastID}
		_, err = tx.Exec(ctx, `
			INSERT INTO outbox_cleanup_boundary (id, last_generation, last_txid, last_id) VALUES (1, $1, $2, $3)
			ON CONFLICT (id) DO UPDATE
			   SET last_generation = EXCLUDED.last_generation, last_txid = EXCLUDED.last_txid, last_id = EXCLUDED.last_id, updated_at = now()
			 WHERE (outbox_cleanup_boundary.last_generation, outbox_cleanup_boundary.last_txid, outbox_cleanup_boundary.last_id)
			     < (EXCLUDED.last_generation, EXCLUDED.last_txid, EXCLUDED.last_id)`, last.Generation, last.TxID, last.ID)
		if err != nil {
			return fmt.Errorf("db: move outbox cleanup boundary: %w", err)
		}
		return nil
	})
	return n, err
}
