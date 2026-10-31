package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestTrustedProxiesAreCIDRs(t *testing.T) {
	config := mustLoad(t, fixture{file: "auth:\n  trustedProxies: [10.0.0.0/8, \"fd00::/8\"]\n"})
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	if !slices.Equal(config.Auth.TrustedProxies, want) {
		t.Fatalf("trustedProxies = %v, want %v", config.Auth.TrustedProxies, want)
	}
	if got := mustLoad(t, fixture{}).Auth.TrustedProxies; len(got) != 0 {
		t.Fatalf("default trustedProxies = %v, want none", got)
	}
	problems := mustProblems(t, fixture{file: "auth:\n  trustedProxies: [10.0.0.0/8, 10.0.0.1]\n"})
	if len(problems) != 1 || problems[0].Path != "auth.trustedProxies[1]" || !strings.Contains(problems[0].Message, "is not a CIDR prefix") ||
		!strings.Contains(problems[0].Hint, "10.0.0.0/8") {
		t.Fatalf("problems = %v, want one CIDR problem at auth.trustedProxies[1]", problems)
	}
}

// Trusted proxies set one header family; the default is the X-Forwarded-* family that common ingresses append to.
func TestTrustedProxyHeader(t *testing.T) {
	if got := mustLoad(t, fixture{}).Auth.TrustedProxyHeader; got != TrustedProxyHeaderXForwarded {
		t.Fatalf("default trustedProxyHeader = %q, want %q", got, TrustedProxyHeaderXForwarded)
	}
	if got := mustLoad(t, fixture{file: "auth:\n  trustedProxyHeader: forwarded\n"}).Auth.TrustedProxyHeader; got != TrustedProxyHeaderForwarded {
		t.Fatalf("file trustedProxyHeader = %q, want %q", got, TrustedProxyHeaderForwarded)
	}
	env := map[string]string{"IDEKUBE_AUTH_TRUSTED_PROXY_HEADER": "forwarded"}
	if got := mustLoad(t, fixture{env: env}).Auth.TrustedProxyHeader; got != TrustedProxyHeaderForwarded {
		t.Fatalf("environment trustedProxyHeader = %q, want %q", got, TrustedProxyHeaderForwarded)
	}
	problem := findProblem(t, mustProblems(t, fixture{file: "auth:\n  trustedProxyHeader: both\n"}), "auth.trustedProxyHeader")
	if !strings.Contains(problem.Message, "is not an allowed value") {
		t.Fatalf("problem = %v, want the value rejected", problem)
	}
}

func TestTimerDurationsMustBePositiveAndOrdered(t *testing.T) {
	tests := []struct {
		name string
		sets []string
		path string
		want string
	}{
		{"zero shutdown timeout", []string{"server.shutdownTimeout=0s"}, "server.shutdownTimeout", "must be positive"},
		{"zero sample interval", []string{"db.outbox.sampleInterval=0s"}, "db.outbox.sampleInterval", "must be positive"},
		{"zero cleanup interval", []string{"db.outbox.cleanupInterval=0s"}, "db.outbox.cleanupInterval", "must be positive"},
		{"zero purge interval", []string{"db.idempotency.purgeInterval=0s"}, "db.idempotency.purgeInterval", "must be positive"},
		{"zero audit append timeout", []string{"observability.audit.localFile.appendTimeout=0s"}, "observability.audit.localFile.appendTimeout", "must be positive"},
		{"renewal not before expiry", []string{"controller.globalLease.ttl=5s", "controller.globalLease.renewInterval=5s"}, "controller.globalLease.renewInterval", "is not shorter than ttl"},
		{"backoff out of order", []string{"db.listener.reconnectMinBackoff=10s", "db.listener.reconnectMaxBackoff=1s"}, "db.listener.reconnectMaxBackoff", "is below reconnectMinBackoff"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := mustProblems(t, fixture{sets: tt.sets})
			if !slices.ContainsFunc(problems, func(p Problem) bool { return p.Path == tt.path && strings.Contains(p.Message, tt.want) && p.Hint != "" }) {
				t.Fatalf("problems = %v, want %q at %s with a hint", problems, tt.want, tt.path)
			}
		})
	}
}
