-- Idempotency-Key records. response never holds one-time plaintext; batch items are recorded under <key>/<itemId>.
CREATE TABLE IF NOT EXISTS idempotency_keys (
  key          text        PRIMARY KEY,
  principal_id text        NOT NULL,
  method       text        NOT NULL,
  request_hash bytea       NOT NULL,
  response     bytea,
  completed    boolean     NOT NULL DEFAULT false,
  expires_at   timestamptz NOT NULL,
  CONSTRAINT idempotency_keys_completed_response CHECK (NOT completed OR response IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS idempotency_keys_expires_at ON idempotency_keys (expires_at);
