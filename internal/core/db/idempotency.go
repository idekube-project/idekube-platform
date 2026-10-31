package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
)

type IdempotencyRecord struct {
	Key       string
	Response  []byte
	Completed bool
	ExpiresAt time.Time
}

// IdempotencyStore records Idempotency-Key requests in the caller's transaction. Keys are scoped to the principal that
// sent them: the same key of two principals names two records. Responses must never contain one-time plaintext such as
// a newly issued token shown once: store a response without it. The store cannot detect such content.
type IdempotencyStore interface {
	// Begin creates the record, or returns the principal's live record for the key with existing set. A record of
	// another method or request hash fails with ErrConflict and never reveals its response.
	Begin(ctx context.Context, tx Tx, key, principalID, method string, requestHash []byte) (rec IdempotencyRecord, existing bool, err error)
	// Complete stores the response of the principal's begun, uncompleted record.
	Complete(ctx context.Context, tx Tx, key, principalID string, response []byte) error
}

type IdempotencyConfig struct {
	TTL time.Duration
}

type idempotencyStore struct {
	ttl time.Duration
}

var _ IdempotencyStore = idempotencyStore{}

func NewIdempotencyStore(config IdempotencyConfig) (IdempotencyStore, error) {
	if config.TTL < time.Microsecond {
		return nil, fmt.Errorf("db: idempotency TTL %s must be positive", config.TTL)
	}
	return idempotencyStore{ttl: config.TTL}, nil
}

type idempotencyRequest struct {
	key, principalID, method string
	requestHash              []byte
}

func (r idempotencyRequest) validate() error {
	if r.key == "" || r.principalID == "" || r.method == "" || len(r.requestHash) == 0 {
		return errors.New("db: idempotency record needs a key, principal, method, and request hash")
	}
	return nil
}

func (s idempotencyStore) Begin(ctx context.Context, tx Tx, key, principalID, method string, requestHash []byte) (IdempotencyRecord, bool, error) {
	if tx == nil {
		return IdempotencyRecord{}, false, errors.New("db: idempotency record without a transaction")
	}
	req := idempotencyRequest{key: key, principalID: principalID, method: method, requestHash: requestHash}
	if err := req.validate(); err != nil {
		return IdempotencyRecord{}, false, err
	}
	return beginIdempotency(ctx, tx, req, "now() + $5::bigint * interval '1 microsecond'", s.ttl.Microseconds())
}

func (s idempotencyStore) Complete(ctx context.Context, tx Tx, key, principalID string, response []byte) error {
	return completeIdempotency(ctx, tx, key, principalID, response)
}

// beginIdempotency inserts the record, replacing an expired one; expiresAt is the SQL expression for $5. A concurrent
// Begin of the same key waits on the unique index until the first transaction ends, so the two serialize.
func beginIdempotency(ctx context.Context, tx Tx, req idempotencyRequest, expiresAt string, expiresArg any) (IdempotencyRecord, bool, error) {
	rec := IdempotencyRecord{Key: req.key}
	err := tx.QueryRow(ctx, `
		INSERT INTO idempotency_keys (key, principal_id, method, request_hash, completed, expires_at)
		VALUES ($1, $2, $3, $4, false, `+expiresAt+`)
		ON CONFLICT (principal_id, key) DO UPDATE
		   SET method = EXCLUDED.method, request_hash = EXCLUDED.request_hash,
		       response = NULL, completed = false, expires_at = EXCLUDED.expires_at
		 WHERE idempotency_keys.expires_at <= now()
		RETURNING expires_at`, req.key, req.principalID, req.method, req.requestHash, expiresArg).Scan(&rec.ExpiresAt)
	if err == nil {
		return rec, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return IdempotencyRecord{}, false, fmt.Errorf("db: begin idempotency key: %w", err)
	}
	var method string
	var requestHash []byte
	err = tx.QueryRow(ctx, `
		SELECT method, request_hash, response, completed, expires_at FROM idempotency_keys WHERE principal_id = $1 AND key = $2`,
		req.principalID, req.key).
		Scan(&method, &requestHash, &rec.Response, &rec.Completed, &rec.ExpiresAt)
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("db: read idempotency key: %w", err)
	}
	if method != req.method || !bytes.Equal(requestHash, req.requestHash) {
		return IdempotencyRecord{}, false, fmt.Errorf("db: idempotency key reused for a different request: %w", ErrConflict)
	}
	return rec, true, nil
}

func completeIdempotency(ctx context.Context, tx Tx, key, principalID string, response []byte) error {
	if tx == nil {
		return errors.New("db: idempotency record without a transaction")
	}
	if response == nil {
		response = []byte{}
	}
	n, err := tx.Exec(ctx, "UPDATE idempotency_keys SET response = $3, completed = true WHERE principal_id = $1 AND key = $2 AND NOT completed",
		principalID, key, response)
	if err != nil {
		return fmt.Errorf("db: complete idempotency key: %w", err)
	}
	if n > 0 {
		return nil
	}
	var completed bool
	err = tx.QueryRow(ctx, "SELECT completed FROM idempotency_keys WHERE principal_id = $1 AND key = $2", principalID, key).Scan(&completed)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("db: complete idempotency key that was never begun: %w", ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("db: complete idempotency key: %w", err)
	}
	return fmt.Errorf("db: idempotency key already completed: %w", ErrConflict)
}

// PurgeExpiredIdempotencyKeys deletes up to limit expired records in tx; the global lease holder repeats it in short
// transactions until it returns fewer than limit. A record that a concurrent Begin renewed while the purge waited for
// its row lock is rechecked and kept.
func PurgeExpiredIdempotencyKeys(ctx context.Context, tx Tx, limit int) (int64, error) {
	if tx == nil {
		return 0, errors.New("db: idempotency purge without a transaction")
	}
	if limit < 1 {
		return 0, fmt.Errorf("db: idempotency purge limit %d must be at least 1", limit)
	}
	n, err := tx.Exec(ctx, `
		DELETE FROM idempotency_keys WHERE (principal_id, key) IN (
		  SELECT principal_id, key FROM idempotency_keys WHERE expires_at <= now() ORDER BY expires_at LIMIT $1)
		   AND expires_at <= now()`, limit)
	if err != nil {
		return 0, fmt.Errorf("db: purge idempotency keys: %w", err)
	}
	return n, nil
}
