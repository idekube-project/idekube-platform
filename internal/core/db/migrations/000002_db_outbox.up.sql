-- Single outbox for domain and audit events. Positions are (generation, txid, id); readers only see rows below the commit watermark.
CREATE TABLE IF NOT EXISTS outbox (
  id         text        PRIMARY KEY,
  generation bigint      NOT NULL DEFAULT idk_db_generation(),
  txid       xid8        NOT NULL DEFAULT pg_current_xact_id(),
  category   text        NOT NULL CHECK (category IN ('DOMAIN', 'AUDIT')),
  event_name text        NOT NULL,
  payload    bytea       NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS outbox_gen_txid_id ON outbox (generation, txid, id);

CREATE TABLE IF NOT EXISTS outbox_cursors (
  consumer        text        PRIMARY KEY,
  last_generation bigint      NOT NULL,
  last_txid       xid8        NOT NULL,
  last_id         text        NOT NULL,
  updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Largest position cleanup has deleted, shared by every replica's broadcast readers; no row until the first deletion.
CREATE TABLE IF NOT EXISTS outbox_cleanup_boundary (
  id              integer     PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  last_generation bigint      NOT NULL,
  last_txid       xid8        NOT NULL,
  last_id         text        NOT NULL,
  updated_at      timestamptz NOT NULL DEFAULT now()
);
