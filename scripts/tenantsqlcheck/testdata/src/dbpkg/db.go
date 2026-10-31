package dbpkg

const (
	owned     = "SELECT 1 FROM outbox o JOIN shard_leases l ON true WHERE EXISTS (SELECT 1 FROM leases FOR SHARE)"
	cte       = "WITH gone AS (DELETE FROM outbox RETURNING id), newest AS (SELECT id FROM gone) SELECT n.id FROM (SELECT 1) AS one LEFT JOIN newest n ON true"
	catalogs  = "SELECT backend_xid FROM pg_stat_activity, pg_catalog.pg_prepared_xacts JOIN information_schema.tables ON true"
	functions = "SELECT x FROM unnest($1::text[]) AS u(x), outbox WHERE extract(epoch FROM now()) > 0"
	locking   = "SELECT id FROM outbox WHERE id IS DISTINCT FROM $1 FOR UPDATE SKIP LOCKED"
	upsert    = "INSERT INTO leases (name) VALUES ($1) ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder"
	prose     = "db: set writeback lock timeout: %w"
	prose2    = "db: update cursor %q from the table"
	casts     = "SELECT '0'::xid8, $1::bigint * interval '1 microsecond'"
)

func foreign() []string {
	return []string{
		"SELECT id FROM settings",
		"UPDATE gizmos SET id = 1",
		" FROM scratch WHERE id = $1",
		"INSERT INTO settings (id) VALUES (1)",
		"WITH x AS (SELECT 1) DELETE FROM gizmos",
	}
}
