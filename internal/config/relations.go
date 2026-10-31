package config

import (
	"fmt"
	"time"
)

// relationProblems checks what the schema cannot express: durations that drive timers must be positive, and related
// keys must be ordered.
func relationProblems(config *PlatformConfig) []Problem {
	positive := []struct {
		path  string
		value time.Duration
	}{
		{"server.readHeaderTimeout", config.Server.ReadHeaderTimeout},
		{"server.idleTimeout", config.Server.IdleTimeout},
		{"server.shutdownTimeout", config.Server.ShutdownTimeout},
		{"controller.globalLease.ttl", config.Controller.GlobalLease.TTL},
		{"controller.globalLease.renewInterval", config.Controller.GlobalLease.RenewInterval},
		{"db.listener.reconnectMinBackoff", config.DB.Listener.ReconnectMinBackoff},
		{"db.listener.reconnectMaxBackoff", config.DB.Listener.ReconnectMaxBackoff},
		{"db.listener.pingInterval", config.DB.Listener.PingInterval},
		{"db.outbox.cleanupInterval", config.DB.Outbox.CleanupInterval},
		{"db.outbox.sampleInterval", config.DB.Outbox.SampleInterval},
		{"db.idempotency.purgeInterval", config.DB.Idempotency.PurgeInterval},
		{"observability.audit.localFile.appendTimeout", config.Observability.Audit.LocalFile.AppendTimeout},
	}
	var problems []Problem
	for _, key := range positive {
		if key.value <= 0 {
			problems = append(problems, Problem{Path: key.path, Message: "must be positive", Hint: "use a Go duration such as 5s"})
		}
	}
	lease := config.Controller.GlobalLease
	if lease.RenewInterval > 0 && lease.TTL > 0 && lease.RenewInterval >= lease.TTL {
		problems = append(problems, Problem{
			Path:    "controller.globalLease.renewInterval",
			Message: fmt.Sprintf("%s is not shorter than ttl %s", lease.RenewInterval, lease.TTL),
			Hint:    "renew several times per ttl, for example every third of it",
		})
	}
	listener := config.DB.Listener
	if listener.ReconnectMinBackoff > 0 && listener.ReconnectMaxBackoff < listener.ReconnectMinBackoff {
		problems = append(problems, Problem{
			Path:    "db.listener.reconnectMaxBackoff",
			Message: fmt.Sprintf("%s is below reconnectMinBackoff %s", listener.ReconnectMaxBackoff, listener.ReconnectMinBackoff),
			Hint:    "use a value of at least reconnectMinBackoff",
		})
	}
	return problems
}
