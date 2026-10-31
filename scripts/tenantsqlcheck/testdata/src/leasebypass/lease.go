package leasebypass

func bypass() []string {
	return []string{
		"UPDATE shard_leases SET epoch = epoch + 1",
		"SELECT holder FROM leases WHERE name = 'global'",
		"SELECT 1 FROM outbox",
	}
}
