package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type BatchItemOutcome string

const (
	BatchSucceeded BatchItemOutcome = "SUCCEEDED"
	BatchSkipped   BatchItemOutcome = "SKIPPED"
	BatchFailed    BatchItemOutcome = "FAILED"
	// BatchNotRun marks items left after the batch stopped; they are not recorded, so a replay runs them.
	BatchNotRun BatchItemOutcome = "NOT_RUN"
)

type BatchItemResult struct {
	ItemID  string
	Outcome BatchItemOutcome
	// Reason is the error reason of a skipped or failed item, such as WORKSPACE_NOT_STOPPED.
	Reason string
}

// BatchRunner applies one command to many items, each in its own short transaction, for the batch operations that are
// exempt from one transaction per RPC.
type BatchRunner interface {
	// Run calls fn for each item in a separate transaction, which commits when fn returns a nil error. With an
	// idempotency key, whose record the caller began beforehand for principalID, each committed item is recorded under
	// key + IdempotencySubKeySeparator + itemID for the same principal, and a replay returns the recorded result without
	// calling fn again. fn returning ErrBatchStop rolls the item back and ends the batch: it and the remaining items are
	// NOT_RUN. Any other error rolls the item back; with outcome FAILED and a reason the item fails unrecorded and the
	// batch continues, otherwise Run returns the error together with the results so far.
	Run(ctx context.Context, idempotencyKey, principalID string, itemIDs []string, fn func(ctx context.Context, tx Tx, itemID string) (BatchItemOutcome, string, error)) ([]BatchItemResult, error)
}

var ErrBatchStop = errors.New("db: batch precondition no longer holds")

// IdempotencySubKeySeparator joins a batch's Idempotency-Key and an item ID into the item's key, so keys that clients
// send must not contain it.
const IdempotencySubKeySeparator = "/"

type batchRunner struct {
	runner TxRunner
}

var _ BatchRunner = batchRunner{}

func NewBatchRunner(runner TxRunner) (BatchRunner, error) {
	if runner == nil {
		return nil, errors.New("db: batch runner needs a TxRunner")
	}
	return batchRunner{runner: runner}, nil
}

type batchParent struct {
	request   idempotencyRequest
	expiresAt time.Time
}

type batchRecord struct {
	Outcome BatchItemOutcome `json:"outcome"`
	Reason  string           `json:"reason,omitempty"`
}

var errBatchItemRollback = errors.New("db: batch item rolled back")

func (b batchRunner) Run(ctx context.Context, key, principalID string, itemIDs []string, fn func(ctx context.Context, tx Tx, itemID string) (BatchItemOutcome, string, error)) ([]BatchItemResult, error) {
	if fn == nil {
		return nil, errors.New("db: batch without a function")
	}
	seen := make(map[string]bool, len(itemIDs))
	for _, id := range itemIDs {
		if id == "" || seen[id] {
			return nil, fmt.Errorf("db: batch item ID %q is empty or repeated", id)
		}
		seen[id] = true
	}
	var parent *batchParent
	if key != "" {
		p, err := b.parent(ctx, key, principalID)
		if err != nil {
			return nil, err
		}
		parent = &p
	}
	results := make([]BatchItemResult, 0, len(itemIDs))
	for i, id := range itemIDs {
		if err := ctx.Err(); err != nil {
			return notRun(results, itemIDs[i:]), fmt.Errorf("db: batch interrupted: %w", err)
		}
		result, stop, err := b.runItem(ctx, parent, id, fn)
		if err != nil {
			return notRun(results, itemIDs[i:]), err
		}
		if stop {
			return notRun(results, itemIDs[i:]), nil
		}
		results = append(results, result)
	}
	return results, nil
}

func notRun(results []BatchItemResult, remaining []string) []BatchItemResult {
	for _, id := range remaining {
		results = append(results, BatchItemResult{ItemID: id, Outcome: BatchNotRun})
	}
	return results
}

func (b batchRunner) parent(ctx context.Context, key, principalID string) (batchParent, error) {
	if principalID == "" {
		return batchParent{}, errors.New("db: batch idempotency key without a principal")
	}
	p := batchParent{request: idempotencyRequest{key: key, principalID: principalID}}
	err := b.runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		return tx.QueryRow(ctx, `
			SELECT method, request_hash, expires_at FROM idempotency_keys WHERE principal_id = $1 AND key = $2 AND expires_at > now()`,
			principalID, key).
			Scan(&p.request.method, &p.request.requestHash, &p.expiresAt)
	})
	if errors.Is(err, ErrNotFound) {
		return batchParent{}, fmt.Errorf("db: batch idempotency key %q has no live record; begin it before the batch: %w", key, ErrNotFound)
	}
	if err != nil {
		return batchParent{}, fmt.Errorf("db: read batch idempotency key %q: %w", key, err)
	}
	return p, nil
}

func (b batchRunner) runItem(ctx context.Context, parent *batchParent, id string, fn func(ctx context.Context, tx Tx, itemID string) (BatchItemOutcome, string, error)) (BatchItemResult, bool, error) {
	var result BatchItemResult
	var stop, failed bool
	err := b.runner.InTx(ctx, TxOptions{}, func(ctx context.Context, tx Tx) error {
		var sub idempotencyRequest
		if parent != nil {
			sub = parent.request
			sub.key = parent.request.key + IdempotencySubKeySeparator + id
			rec, existing, err := beginIdempotency(ctx, tx, sub, "$5::timestamptz", parent.expiresAt)
			if err != nil {
				return fmt.Errorf("db: batch item %s: %w", id, err)
			}
			if existing {
				result, err = decodeBatchRecord(id, rec)
				return err
			}
		}
		outcome, reason, err := fn(ctx, tx, id)
		switch {
		case errors.Is(err, ErrBatchStop):
			stop = true
			return errBatchItemRollback
		case err != nil && outcome == BatchFailed && reason != "":
			failed = true
			result = BatchItemResult{ItemID: id, Outcome: BatchFailed, Reason: reason}
			return errBatchItemRollback
		case err != nil:
			return fmt.Errorf("db: batch item %s: %w", id, err)
		}
		if err := validateOutcome(outcome, reason); err != nil {
			return fmt.Errorf("db: batch item %s: %w", id, err)
		}
		result = BatchItemResult{ItemID: id, Outcome: outcome, Reason: reason}
		if parent == nil {
			return nil
		}
		response, err := json.Marshal(batchRecord{Outcome: outcome, Reason: reason})
		if err != nil {
			return fmt.Errorf("db: batch item %s: %w", id, err)
		}
		return completeIdempotency(ctx, tx, sub.key, sub.principalID, response)
	})
	if (stop || failed) && rolledBackCleanly(err) {
		return result, stop, nil
	}
	if err != nil {
		return BatchItemResult{}, false, err
	}
	return result, false, nil
}

// rolledBackCleanly reports whether the item transaction ended only because the runner asked for a rollback, and not
// also because the rollback itself failed.
func rolledBackCleanly(err error) bool {
	var joined interface{ Unwrap() []error }
	return errors.Is(err, errBatchItemRollback) && !errors.As(err, &joined)
}

func validateOutcome(outcome BatchItemOutcome, reason string) error {
	switch outcome {
	case BatchSucceeded:
		return nil
	case BatchSkipped, BatchFailed:
		if reason == "" {
			return fmt.Errorf("%s without a reason", outcome)
		}
		return nil
	}
	return fmt.Errorf("outcome %q is not SUCCEEDED, SKIPPED, or FAILED", outcome)
}

func decodeBatchRecord(id string, rec IdempotencyRecord) (BatchItemResult, error) {
	if !rec.Completed {
		return BatchItemResult{}, fmt.Errorf("db: batch item %s has an uncompleted record", id)
	}
	var r batchRecord
	if err := json.Unmarshal(rec.Response, &r); err != nil {
		return BatchItemResult{}, fmt.Errorf("db: batch item %s: decode recorded result: %w", id, err)
	}
	if err := validateOutcome(r.Outcome, r.Reason); err != nil {
		return BatchItemResult{}, fmt.Errorf("db: batch item %s: recorded result: %w", id, err)
	}
	return BatchItemResult{ItemID: id, Outcome: r.Outcome, Reason: r.Reason}, nil
}
