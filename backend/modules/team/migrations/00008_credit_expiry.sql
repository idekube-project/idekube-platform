-- Credit expiration lots (FEFO accounting) and credit request validity.

-- +goose Up
ALTER TABLE credit_ledger ADD COLUMN expires_at timestamptz;
ALTER TABLE credit_ledger ADD COLUMN remaining bigint DEFAULT 0 NOT NULL;
ALTER TABLE credit_ledger ADD CONSTRAINT ck_credit_ledger_remaining
    CHECK (remaining >= 0 AND (expires_at IS NOT NULL OR remaining = 0));

-- contract: expand ck_credit_ledger_kind to allow 'expire' entries alongside grant, allowance and usage.
ALTER TABLE credit_ledger DROP CONSTRAINT ck_credit_ledger_kind;
ALTER TABLE credit_ledger ADD CONSTRAINT ck_credit_ledger_kind
    CHECK (kind IN ('grant', 'allowance', 'usage', 'expire'));

CREATE INDEX ix_credit_ledger_expiring
    ON credit_ledger (team_id, expires_at, id)
    WHERE expires_at IS NOT NULL AND remaining > 0;

CREATE INDEX ix_credit_ledger_expires_at
    ON credit_ledger (expires_at, team_id)
    WHERE expires_at IS NOT NULL AND remaining > 0;

ALTER TABLE team_requests ADD COLUMN credit_validity varchar(16);
ALTER TABLE team_requests ADD COLUMN credit_expires_at timestamptz;
ALTER TABLE team_requests ADD CONSTRAINT ck_team_requests_credit_validity
    CHECK (credit_validity IS NULL OR credit_validity IN ('permanent', '7d', '1m'));

-- +goose Down
ALTER TABLE team_requests DROP CONSTRAINT ck_team_requests_credit_validity;
ALTER TABLE team_requests DROP COLUMN credit_expires_at;
ALTER TABLE team_requests DROP COLUMN credit_validity;

DROP INDEX ix_credit_ledger_expires_at;
DROP INDEX ix_credit_ledger_expiring;

ALTER TABLE credit_ledger DROP CONSTRAINT ck_credit_ledger_kind;
ALTER TABLE credit_ledger ADD CONSTRAINT ck_credit_ledger_kind
    CHECK (kind IN ('grant', 'allowance', 'usage'));

ALTER TABLE credit_ledger DROP CONSTRAINT ck_credit_ledger_remaining;
ALTER TABLE credit_ledger DROP COLUMN remaining;
ALTER TABLE credit_ledger DROP COLUMN expires_at;
