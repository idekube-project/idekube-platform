-- The workers workspaces and volumes run on, and when one is online: one of
-- its agents was heard from within the last 90 seconds, three heartbeats.
-- +goose Up
CREATE TABLE workers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name varchar(63) NOT NULL,
    title varchar(128) DEFAULT '' NOT NULL,
    state varchar(16) DEFAULT 'active' NOT NULL,
    weight integer DEFAULT 1 NOT NULL,
    token_digest bytea,
    token_prefix varchar(16) DEFAULT '' NOT NULL,
    overrides jsonb DEFAULT '{}' NOT NULL,
    domain varchar(253) DEFAULT '' NOT NULL,
    scheme varchar(8) DEFAULT 'https' NOT NULL,
    agent_version varchar(64) DEFAULT '' NOT NULL,
    inventory jsonb DEFAULT '{}' NOT NULL,
    seen_at timestamptz,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT ck_workers_scheme CHECK (scheme IN ('http', 'https')),
    CONSTRAINT ck_workers_state CHECK (state IN ('active', 'cordoned')),
    CONSTRAINT ck_workers_weight CHECK (((weight >= 1) AND (weight <= 1000))),
    CONSTRAINT pk_workers PRIMARY KEY (id),
    CONSTRAINT uq_workers_name UNIQUE (name),
    CONSTRAINT uq_workers_token_digest UNIQUE (token_digest)
);

-- The worker installed with the control plane; its agent is given a token
-- by the deployment.
INSERT INTO workers (name, title) VALUES ('local', 'Local');

CREATE UNIQUE INDEX uq_workers_domain ON workers (domain) WHERE (domain <> '');

-- +goose StatementBegin
CREATE FUNCTION worker_online(seen_at timestamptz) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$
    SELECT coalesce(seen_at > now() - interval '90 seconds', false)
$$;


SET default_tablespace = '';

SET default_table_access_method = heap;
-- +goose StatementEnd

CREATE TRIGGER touch_updated_at BEFORE UPDATE ON workers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- +goose Down
DROP TRIGGER touch_updated_at ON workers;
DROP TABLE workers;
DROP FUNCTION worker_online(timestamp with time zone);
