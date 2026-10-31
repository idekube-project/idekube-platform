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

// OutboxCleaner deletes outbox rows every durable cursor has passed. Only the global lease holder runs it, and calls
// Reset when it stops leading.
type OutboxCleaner struct {
	runner            TxRunner
	config            OutboxCleanupConfig
	deleted           prometheus.Counter
	noDurableConsumer clearableGauge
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

// Reset stops exporting the cleaner's gauge until the next round, so a replica that no longer leads does not keep
// reporting the result of its last round.
func (c *OutboxCleaner) Reset() {
	c.noDurableConsumer.clear()
}

// Cleanup runs one round of batches. A cursor ahead of the transaction counter fails the batch with ErrPositionAhead
// before it deletes anything: its position cannot be trusted as a boundary.
func (c *OutboxCleaner) Cleanup(ctx context.Context) (OutboxCleanupResult, error) {
	var result OutboxCleanupResult
	for {
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("db: outbox cleanup interrupted: %w", err)
		}
		n, found, err := c.deleteBatch(ctx)
		if err != nil {
			return result, err
		}
		if !found {
			c.noDurableConsumer.set(1)
			result.NoDurableConsumer = true
			return result, nil
		}
		c.noDurableConsumer.set(0)
		if n == 0 {
			return result, nil
		}
		result.Deleted += n
		result.Batches++
		c.deleted.Add(float64(n))
	}
}

// deleteBatch deletes up to BatchSize rows at or below the slowest durable cursor; found is false when there is none.
// The batch takes the cursor registration lock before it reads the cursors, so a cursor being registered is either
// visible to it or starts at or after the cleanup boundary this batch moves. The cursors are read before the head, as
// in Next, so a cursor that advanced in between is never taken for one ahead of the transaction counter.
func (c *OutboxCleaner) deleteBatch(ctx context.Context) (n int64, found bool, err error) {
	err = c.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		if err := lockCursorRegistration(ctx, tx); err != nil {
			return err
		}
		var slowest OutboxPosition
		var fastest string
		var fastestPosition OutboxPosition
		err := tx.QueryRow(ctx, `
			SELECT s.last_generation, s.last_txid, s.last_id, f.consumer, f.last_generation, f.last_txid, f.last_id
			  FROM (SELECT last_generation, last_txid, last_id FROM outbox_cursors
			         ORDER BY last_generation, last_txid, last_id LIMIT 1) AS s,
			       (SELECT consumer, last_generation, last_txid, last_id FROM outbox_cursors
			         ORDER BY last_generation DESC, last_txid DESC, last_id DESC LIMIT 1) AS f`).
			Scan(&slowest.Generation, &slowest.TxID, &slowest.ID, &fastest, &fastestPosition.Generation, &fastestPosition.TxID, &fastestPosition.ID)
		switch {
		case errors.Is(err, ErrNotFound):
			return nil
		case err != nil:
			return fmt.Errorf("db: read outbox cursors: %w", err)
		}
		found = true
		head, err := readHead(ctx, tx)
		if err != nil {
			return err
		}
		if head.ahead(fastestPosition) {
			return fmt.Errorf("db: outbox cleanup skipped: cursor %q is ahead of generation %d: %w", fastest, *head.generation, ErrPositionAhead)
		}
		n, err = c.deleteUpTo(ctx, tx, slowest)
		return err
	})
	return n, found, err
}

func (c *OutboxCleaner) deleteUpTo(ctx context.Context, tx Tx, boundary OutboxPosition) (int64, error) {
	var n int64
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
		return 0, fmt.Errorf("db: delete outbox rows: %w", err)
	}
	if n == 0 {
		return 0, nil
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO outbox_cleanup_boundary (id, last_generation, last_txid, last_id) VALUES (1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE
		   SET last_generation = EXCLUDED.last_generation, last_txid = EXCLUDED.last_txid, last_id = EXCLUDED.last_id, updated_at = now()
		 WHERE (outbox_cleanup_boundary.last_generation, outbox_cleanup_boundary.last_txid, outbox_cleanup_boundary.last_id)
		     < (EXCLUDED.last_generation, EXCLUDED.last_txid, EXCLUDED.last_id)`, *lastGeneration, *lastTxID, *lastID)
	if err != nil {
		return 0, fmt.Errorf("db: move outbox cleanup boundary: %w", err)
	}
	return n, nil
}
