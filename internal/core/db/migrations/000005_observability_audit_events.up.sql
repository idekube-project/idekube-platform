-- Audit events (L1): append-only, one partition per UTC month. The primary key includes the partition key, as
-- PostgreSQL requires; every copy of an event carries the time its producer assigned with its id, so (id, time) still
-- deduplicates by event id.
CREATE TABLE IF NOT EXISTS audit_events (
  id               text        NOT NULL,
  time             timestamptz NOT NULL,
  actor_type       text        NOT NULL CHECK (actor_type IN ('USER', 'SERVICE', 'SYSTEM', 'OPERATOR')),
  actor_id         text        NOT NULL,
  actor_ip         text,
  actor_user_agent text,
  action           text        NOT NULL,
  resource_type    text        NOT NULL,
  resource_id      text,
  team_id          text,
  resource_name    text,
  outcome          text        NOT NULL CHECK (outcome IN ('SUCCESS', 'DENIED', 'FAILURE')),
  details          jsonb,
  request_id       text,
  trace_id         text,
  PRIMARY KEY (id, time)
) PARTITION BY RANGE (time);

CREATE INDEX IF NOT EXISTS audit_events_team_time ON audit_events (team_id, time DESC);
CREATE INDEX IF NOT EXISTS audit_events_actor_time ON audit_events (actor_id, time);
CREATE INDEX IF NOT EXISTS audit_events_action_time ON audit_events (action, time);

-- Triggers bind the table owner too, which privileges cannot. Retention drops whole partitions, which no trigger blocks.
CREATE OR REPLACE FUNCTION idk_audit_events_reject_change() RETURNS trigger
  LANGUAGE plpgsql
  AS $$
BEGIN
  RAISE EXCEPTION 'audit_events is append-only: % is not allowed on %', TG_OP, TG_TABLE_NAME
    USING ERRCODE = 'insufficient_privilege';
END
$$;

-- Row triggers on the partitioned table are cloned to every partition, existing and future.
CREATE OR REPLACE TRIGGER audit_events_append_only
  BEFORE UPDATE OR DELETE ON audit_events
  FOR EACH ROW EXECUTE FUNCTION idk_audit_events_reject_change();

-- Statement triggers are not cloned: idk_audit_events_ensure_partitions adds this one to each partition it creates.
CREATE OR REPLACE TRIGGER audit_events_no_truncate
  BEFORE TRUNCATE ON audit_events
  FOR EACH STATEMENT EXECUTE FUNCTION idk_audit_events_reject_change();

-- Creates the missing monthly partitions (UTC) that cover the given times and returns how many it created. Callers
-- pass the times of the events they are about to insert, and the current and next month ahead of time; a concurrent
-- creation of the same partition is not an error.
CREATE OR REPLACE FUNCTION idk_audit_events_ensure_partitions(times timestamptz[]) RETURNS integer
  LANGUAGE plpgsql
  AS $$
DECLARE
  month_start timestamp;
  partition   text;
  created     integer := 0;
BEGIN
  FOR month_start IN
    SELECT DISTINCT date_trunc('month', t AT TIME ZONE 'UTC') FROM unnest(times) AS t WHERE t IS NOT NULL
  LOOP
    partition := 'audit_events_' || to_char(month_start, 'YYYYMM');
    CONTINUE WHEN to_regclass(partition) IS NOT NULL;
    BEGIN
      EXECUTE format('CREATE TABLE %I PARTITION OF audit_events FOR VALUES FROM (%L) TO (%L)',
                     partition, month_start AT TIME ZONE 'UTC', (month_start + interval '1 month') AT TIME ZONE 'UTC');
      EXECUTE format('CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON %I '
                     'FOR EACH STATEMENT EXECUTE FUNCTION idk_audit_events_reject_change()', partition);
      created := created + 1;
    EXCEPTION WHEN duplicate_table OR unique_violation THEN
      NULL;
    END;
  END LOOP;
  RETURN created;
END
$$;

SELECT idk_audit_events_ensure_partitions(
  ARRAY[now(), (date_trunc('month', now() AT TIME ZONE 'UTC') + interval '1 month') AT TIME ZONE 'UTC']);

-- Starts the dispatcher's cursor before every outbox row, so audit events recorded before its first run are not skipped.
INSERT INTO outbox_cursors (consumer, last_generation, last_txid, last_id) VALUES ('audit.dispatcher', 0, '0'::xid8, '')
  ON CONFLICT (consumer) DO NOTHING;
