-- Named leases such as the global lease; holder is unique per acquisition and NULL once released.
CREATE TABLE IF NOT EXISTS leases (
  name       text        PRIMARY KEY,
  holder     text,
  expires_at timestamptz NOT NULL
);

-- Per-Shard lease and fencing epoch. Rows are created on first acquisition; acquisition is the only statement that raises epoch
-- except invalidation. shard_id references a Shard of the runtime module, which owns that table.
CREATE TABLE IF NOT EXISTS shard_leases (
  shard_id          text        PRIMARY KEY,
  agent_instance_id text,
  local_term        bigint      NOT NULL DEFAULT 0 CHECK (local_term >= 0),
  holder_id         text,
  epoch             bigint      NOT NULL DEFAULT 0 CHECK (epoch >= 0),
  expires_at        timestamptz NOT NULL,
  renewed_at        timestamptz NOT NULL
);
