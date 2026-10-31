CREATE TABLE leases (name text PRIMARY KEY, holder text);
CREATE TABLE IF NOT EXISTS shard_leases (shard_id text PRIMARY KEY, epoch bigint NOT NULL);
CREATE TABLE outbox (id text PRIMARY KEY, txid xid8);
