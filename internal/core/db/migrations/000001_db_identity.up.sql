-- Database identity and generation: a single row. Identity columns stay NULL until identity detection first runs.
CREATE TABLE IF NOT EXISTS db_identity (
  id                     integer     PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  system_identifier      bigint,
  timeline_id            integer,
  database_oid           oid,
  generation             bigint      NOT NULL DEFAULT 1 CHECK (generation >= 1),
  changed_at             timestamptz,
  change_reason          text        CHECK (change_reason IN ('IDENTITY_CHANGED', 'POSITION_AHEAD', 'EPOCH_REGRESSION', 'DECLARED')),
  heartbeat_at           timestamptz,
  restore_point_estimate timestamptz,
  lost_window_estimate   interval,
  deletion_not_before    timestamptz,
  hold_deletions         boolean     NOT NULL DEFAULT false,
  hold_reason            text,
  evidence               jsonb       NOT NULL DEFAULT '[]'::jsonb,
  updated_at             timestamptz NOT NULL DEFAULT now()
);

INSERT INTO db_identity (id, generation) VALUES (1, 1) ON CONFLICT (id) DO NOTHING;

-- Column default for generation-stamped positions (outbox, revocations); NULL without the row, so such inserts fail.
CREATE OR REPLACE FUNCTION idk_db_generation() RETURNS bigint
  LANGUAGE sql
  STABLE
  AS $$ SELECT generation FROM db_identity WHERE id = 1 $$;
