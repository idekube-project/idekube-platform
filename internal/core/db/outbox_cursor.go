package db

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// OutboxCursorStore implements OutboxCursor: durable cursors in outbox_cursors and stateless broadcast reads.
type OutboxCursorStore struct {
	runner    TxRunner
	reporter  EvidenceReporter
	fallbacks *prometheus.CounterVec
}

var _ OutboxCursor = (*OutboxCursorStore)(nil)

func NewOutboxCursorStore(runner TxRunner, reporter EvidenceReporter, registerer prometheus.Registerer) (*OutboxCursorStore, error) {
	if runner == nil {
		return nil, errors.New("db: outbox cursor store needs a TxRunner")
	}
	if reporter == nil {
		return nil, errors.New("db: outbox cursor store needs an EvidenceReporter")
	}
	fallbacks, err := registerCollector(registerer, prometheus.NewCounterVec(counterOpts("outbox_broadcast_snapshot_fallback_total",
		"Broadcast readers that rebuilt from a full snapshot because their outbox position expired, by reader."), []string{"reader"}))
	if err != nil {
		return nil, err
	}
	return &OutboxCursorStore{runner: runner, reporter: reporter, fallbacks: fallbacks}, nil
}

// RecordSnapshotFallback counts a broadcast reader's fallback to a full snapshot after ReadFrom returned ErrPositionExpired.
func (s *OutboxCursorStore) RecordSnapshotFallback(reader string) {
	s.fallbacks.WithLabelValues(reader).Inc()
}

var consumerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func validateConsumer(consumer string) error {
	if !consumerName.MatchString(consumer) {
		return fmt.Errorf("db: invalid outbox consumer name %q", consumer)
	}
	return nil
}

func (s *OutboxCursorStore) Next(ctx context.Context, tx Tx, consumer string, filter OutboxFilter, limit int) ([]OutboxEvent, OutboxPosition, error) {
	if err := validateRead(tx, limit); err != nil {
		return nil, OutboxPosition{}, err
	}
	if err := validateConsumer(consumer); err != nil {
		return nil, OutboxPosition{}, err
	}
	args, err := filter.args()
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	cur, err := lockCursor(ctx, tx, consumer)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	// A separate statement after the lock: its snapshot postdates the previous runner's commit, so a cursor that runner
	// advanced is never mistaken for one ahead of the transaction counter.
	head, behindBoundary, err := readHeadAndBoundary(ctx, tx, cur)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	switch {
	case head.ahead(cur):
		return nil, OutboxPosition{}, s.reportAhead(ctx, head, cur, "outbox.cursor/"+consumer, ErrPositionAhead)
	case behindBoundary:
		// Cleanup never passes a durable cursor, so this means rows the consumer has not read are gone.
		return nil, OutboxPosition{}, fmt.Errorf("db: outbox cursor %q at (%d, %d, %q) is behind the cleanup boundary: %w",
			consumer, cur.Generation, cur.TxID, cur.ID, ErrPositionExpired)
	}
	return scanAfter(ctx, tx, cur, args, limit)
}

func (s *OutboxCursorStore) Advance(ctx context.Context, tx Tx, consumer string, pos OutboxPosition) error {
	if tx == nil {
		return errors.New("db: outbox advance without a transaction")
	}
	if err := validateConsumer(consumer); err != nil {
		return err
	}
	if pos.Generation < 0 {
		return fmt.Errorf("db: outbox position with negative generation %d", pos.Generation)
	}
	n, err := tx.Exec(ctx, `
		UPDATE outbox_cursors SET last_generation = $2, last_txid = $3, last_id = $4, updated_at = now()
		 WHERE consumer = $1 AND (last_generation, last_txid, last_id) < ($2, $3, $4)`, consumer, pos.Generation, pos.TxID, pos.ID)
	if err != nil {
		return fmt.Errorf("db: advance outbox cursor %q: %w", consumer, err)
	}
	if n > 0 {
		return nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM outbox_cursors WHERE consumer = $1)", consumer).Scan(&exists); err != nil {
		return fmt.Errorf("db: advance outbox cursor %q: %w", consumer, err)
	}
	if !exists {
		return fmt.Errorf("db: outbox consumer %q is not registered: %w", consumer, ErrNotFound)
	}
	return nil
}

func (s *OutboxCursorStore) Register(ctx context.Context, consumer string) error {
	if err := validateConsumer(consumer); err != nil {
		return err
	}
	err := s.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		if err := lockCursorRegistration(ctx, tx); err != nil {
			return err
		}
		pos, err := currentPosition(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO outbox_cursors (consumer, last_generation, last_txid, last_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (consumer) DO NOTHING`, consumer, pos.Generation, pos.TxID, pos.ID)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: register outbox consumer %q: %w", consumer, err)
	}
	return nil
}

func (s *OutboxCursorStore) Unregister(ctx context.Context, consumer string) error {
	if err := validateConsumer(consumer); err != nil {
		return err
	}
	return s.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		n, err := tx.Exec(ctx, "DELETE FROM outbox_cursors WHERE consumer = $1", consumer)
		if err != nil {
			return fmt.Errorf("db: unregister outbox consumer %q: %w", consumer, err)
		}
		if n == 0 {
			return fmt.Errorf("db: outbox consumer %q is not registered: %w", consumer, ErrNotFound)
		}
		return nil
	})
}

// CursorPosition reads a durable cursor and locks its row until tx ends, so the cursor cannot move before the caller
// acts on the position.
func (s *OutboxCursorStore) CursorPosition(ctx context.Context, tx Tx, consumer string) (OutboxPosition, error) {
	if tx == nil {
		return OutboxPosition{}, errors.New("db: outbox cursor position without a transaction")
	}
	if err := validateConsumer(consumer); err != nil {
		return OutboxPosition{}, err
	}
	return lockCursor(ctx, tx, consumer)
}

func lockCursor(ctx context.Context, tx Tx, consumer string) (OutboxPosition, error) {
	var cur OutboxPosition
	err := tx.QueryRow(ctx, "SELECT last_generation, last_txid, last_id FROM outbox_cursors WHERE consumer = $1 FOR UPDATE", consumer).
		Scan(&cur.Generation, &cur.TxID, &cur.ID)
	if errors.Is(err, ErrNotFound) {
		return OutboxPosition{}, fmt.Errorf("db: outbox consumer %q is not registered: %w", consumer, ErrNotFound)
	}
	if err != nil {
		return OutboxPosition{}, fmt.Errorf("db: lock outbox cursor %q: %w", consumer, err)
	}
	return cur, nil
}

func (s *OutboxCursorStore) ReadFrom(ctx context.Context, tx Tx, pos OutboxPosition, filter OutboxFilter, limit int) ([]OutboxEvent, OutboxPosition, error) {
	if err := validateRead(tx, limit); err != nil {
		return nil, OutboxPosition{}, err
	}
	args, err := filter.args()
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	events, last, err := scanAfter(ctx, tx, pos, args, limit)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	// Checked after the read: cleanup moves the boundary in the transaction that deletes, so any row the read missed
	// because cleanup deleted it shows up here as a boundary past pos.
	head, behindBoundary, err := readHeadAndBoundary(ctx, tx, pos)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	switch {
	case head.ahead(pos):
		return nil, OutboxPosition{}, s.reportAhead(ctx, head, pos, "outbox.broadcast", ErrPositionExpired)
	case pos.Generation < *head.generation:
		return nil, OutboxPosition{}, fmt.Errorf("db: outbox position of generation %d, now %d: %w", pos.Generation, *head.generation, ErrPositionExpired)
	case behindBoundary:
		return nil, OutboxPosition{}, fmt.Errorf("db: outbox position is behind the cleanup boundary: %w", ErrPositionExpired)
	}
	return events, last, nil
}

func (s *OutboxCursorStore) CurrentPosition(ctx context.Context, tx Tx) (OutboxPosition, error) {
	if tx == nil {
		return OutboxPosition{}, errors.New("db: outbox position without a transaction")
	}
	return currentPosition(ctx, tx)
}

func (s *OutboxCursorStore) reportAhead(ctx context.Context, head outboxHead, pos OutboxPosition, source string, sentinel error) error {
	ev := Evidence{
		Kind:   evidencePositionAhead,
		Source: source,
		Detail: fmt.Sprintf("outbox position (%d, %d, %q) is not below the next transaction id %d of generation %d",
			pos.Generation, pos.TxID, pos.ID, head.nextTxID, *head.generation),
		Observed:           time.Now(),
		ObservedGeneration: *head.generation,
	}
	if err := s.reporter.ReportEvidence(ctx, ev); err != nil {
		return errors.Join(fmt.Errorf("db: %s: %w", source, sentinel), fmt.Errorf("db: report %s evidence: %w", evidencePositionAhead, err))
	}
	return fmt.Errorf("db: %s: %w", source, sentinel)
}

func validateRead(tx Tx, limit int) error {
	if tx == nil {
		return errors.New("db: outbox read without a transaction")
	}
	if limit < 1 {
		return fmt.Errorf("db: outbox read of %d rows", limit)
	}
	return nil
}

// outboxHead is the current generation and the next transaction id to be assigned. pg_snapshot_xmax stands in for
// pg_current_xact_id: every position a reader legitimately holds is below it, and unlike pg_current_xact_id it assigns
// no transaction id, so read-only polls never hold back the watermark themselves.
type outboxHead struct {
	generation *int64
	nextTxID   uint64
}

func (h outboxHead) check() error {
	if h.generation == nil {
		return errors.New("db: database generation is unavailable; is the db_identity row missing?")
	}
	return nil
}

func (h outboxHead) ahead(pos OutboxPosition) bool {
	return pos.Generation > *h.generation || (pos.Generation == *h.generation && pos.TxID >= h.nextTxID)
}

func readHead(ctx context.Context, tx Tx) (outboxHead, error) {
	var head outboxHead
	if err := tx.QueryRow(ctx, "SELECT idk_db_generation(), pg_snapshot_xmax(pg_current_snapshot())").Scan(&head.generation, &head.nextTxID); err != nil {
		return outboxHead{}, fmt.Errorf("db: read outbox head: %w", err)
	}
	return head, head.check()
}

// readHeadAndBoundary reads the head and whether the cleanup boundary is past pos in one statement.
func readHeadAndBoundary(ctx context.Context, tx Tx, pos OutboxPosition) (outboxHead, bool, error) {
	var head outboxHead
	var behindBoundary bool
	err := tx.QueryRow(ctx, `
		SELECT idk_db_generation(), pg_snapshot_xmax(pg_current_snapshot()),
		       COALESCE((SELECT (last_generation, last_txid, last_id) > ($1::bigint, $2::xid8, $3::text)
		                   FROM outbox_cleanup_boundary WHERE id = 1), false)`, pos.Generation, pos.TxID, pos.ID).
		Scan(&head.generation, &head.nextTxID, &behindBoundary)
	if err != nil {
		return outboxHead{}, false, fmt.Errorf("db: read outbox head: %w", err)
	}
	return head, behindBoundary, head.check()
}

// lockCursorRegistration serializes Register with each cleanup batch until tx ends. Cleanup cannot see a cursor whose
// registration has not committed, so without the lock it could delete rows that the new cursor starts before.
func lockCursorRegistration(ctx context.Context, tx Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)", advisoryLockClass, outboxCursorsLockObject); err != nil {
		return fmt.Errorf("db: lock outbox cursor registration: %w", err)
	}
	return nil
}

// currentPosition is the largest of the last row below the watermark, the cleanup boundary, and the start of the current
// generation, so a reader resuming from it neither re-reads older rows nor immediately expires.
func currentPosition(ctx context.Context, tx Tx) (OutboxPosition, error) {
	head, err := readHead(ctx, tx)
	if err != nil {
		return OutboxPosition{}, err
	}
	below, err := And(WatermarkPredicate("generation", "txid"))
	if err != nil {
		return OutboxPosition{}, err
	}
	q, err := Join(" ",
		Fragment{SQL: "SELECT generation, txid, id FROM ((SELECT generation, txid, id FROM outbox WHERE"},
		below,
		Fragment{SQL: `ORDER BY generation DESC, txid DESC, id DESC LIMIT 1)
			UNION ALL (SELECT last_generation, last_txid, last_id FROM outbox_cleanup_boundary WHERE id = 1)
			UNION ALL (SELECT $1::bigint, '0'::xid8, '')) AS candidates
			ORDER BY generation DESC, txid DESC, id DESC LIMIT 1`, Args: []any{*head.generation}},
	)
	if err != nil {
		return OutboxPosition{}, err
	}
	var pos OutboxPosition
	if err := tx.QueryRow(ctx, q.SQL, q.Args...).Scan(&pos.Generation, &pos.TxID, &pos.ID); err != nil {
		return OutboxPosition{}, fmt.Errorf("db: read current outbox position: %w", err)
	}
	return pos, nil
}

// scanAfter scans up to limit rows after pos below the watermark. Rows the filter drops are scanned without their payload
// and still move last, so a selective consumer never rescans the same gap.
func scanAfter(ctx context.Context, tx Tx, pos OutboxPosition, filter outboxFilterArgs, limit int) ([]OutboxEvent, OutboxPosition, error) {
	after, err := And(
		Fragment{SQL: "(generation, txid, id) > ($1::bigint, $2::xid8, $3::text)", Args: []any{pos.Generation, pos.TxID, pos.ID}},
		WatermarkPredicate("generation", "txid"),
	)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	const matched = "(cardinality($1::text[]) = 0 OR category = ANY($1)) AND (cardinality($2::text[]) = 0 OR event_name LIKE ANY($2))"
	q, err := Join(" ",
		Fragment{SQL: "SELECT id, generation, txid, category, event_name, created_at, " + matched + ", CASE WHEN " + matched +
			" THEN payload END FROM outbox WHERE", Args: []any{filter.categories, filter.patterns}},
		after,
		Fragment{SQL: "ORDER BY generation, txid, id LIMIT $1", Args: []any{limit}},
	)
	if err != nil {
		return nil, OutboxPosition{}, err
	}
	rows, err := tx.Query(ctx, q.SQL, q.Args...)
	if err != nil {
		return nil, OutboxPosition{}, fmt.Errorf("db: read outbox: %w", err)
	}
	defer rows.Close()
	events := []OutboxEvent{}
	last := pos
	for rows.Next() {
		var ev OutboxEvent
		var category string
		var keep bool
		if err := rows.Scan(&ev.ID, &ev.Generation, &ev.TxID, &category, &ev.Name, &ev.CreatedAt, &keep, &ev.Payload); err != nil {
			return nil, OutboxPosition{}, fmt.Errorf("db: read outbox: %w", err)
		}
		last = OutboxPosition{Generation: ev.Generation, TxID: ev.TxID, ID: ev.ID}
		if keep {
			ev.Category = OutboxCategory(category)
			events = append(events, ev)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, OutboxPosition{}, fmt.Errorf("db: read outbox: %w", err)
	}
	return events, last, nil
}
