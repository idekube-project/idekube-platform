package access

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestDecideRejectsInvalidCredentialsWithoutDB(t *testing.T) {
	t.Parallel()
	// Pool is nil: any database call would panic, proving invalid credentials
	// are rejected purely on HMAC verification with zero DB round-trips.
	a := &Access{
		d: &module.Deps{
			Signer: security.NewSigner("test-secret"),
		},
	}
	out, err := a.decide(t.Context(), uuid.New(), &workerv1.Authorize{
		Workspace: "ws-1",
		Ticket:    "forged",
		Session:   "also-forged",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Allowed {
		t.Fatal("expected forged credentials to be denied")
	}
}

func TestClassifyActivityStrictAndLegacy(t *testing.T) {
	t.Parallel()
	const threshold = 8192

	// Legacy agent reports only Bytes: treat as both total and workspace traffic,
	// and do not emit connection state.
	legacy := classifyActivity(&workerv1.Activity{
		Bytes: map[string]uint64{"a": 10000, "b": 500},
	}, threshold)
	slices.Sort(legacy.total)
	slices.Sort(legacy.workspace)
	if !slices.Equal(legacy.total, []string{"a"}) || !slices.Equal(legacy.workspace, []string{"a"}) {
		t.Fatalf("unexpected legacy classification: %+v", legacy)
	}
	if len(legacy.connected) != 0 || len(legacy.disconnected) != 0 {
		t.Fatalf("legacy agent should not set connected/disconnected: %+v", legacy)
	}

	// Strict-capable agent separates sidecar-only traffic from workspace traffic
	// and reports active connections.
	strict := classifyActivity(&workerv1.Activity{
		Bytes: map[string]uint64{
			"sidecar-only": 50000,
			"active-ws":    20000,
			"http-burst":   12000,
			"open-idle":    100,
		},
		WsBytes: map[string]uint64{
			"active-ws":  15000,
			"http-burst": 12000,
			"open-idle":  100,
		},
		ActiveConnections: map[string]uint32{
			"sidecar-only": 0,
			"active-ws":    2,
			"http-burst":   0, // short-lived HTTP request finished before scrape
			"open-idle":    1, // open tab, no traffic above threshold
			"abandoned":    0,
		},
	}, threshold)
	slices.Sort(strict.total)
	slices.Sort(strict.workspace)
	slices.Sort(strict.connected)
	slices.Sort(strict.disconnected)
	if !slices.Equal(strict.total, []string{"active-ws", "http-burst", "sidecar-only"}) {
		t.Fatalf("unexpected total: %v", strict.total)
	}
	if !slices.Equal(strict.workspace, []string{"active-ws", "http-burst"}) {
		t.Fatalf("sidecar-only traffic must not enter workspace activity: %v", strict.workspace)
	}
	if !slices.Equal(strict.connected, []string{"active-ws", "http-burst", "open-idle"}) {
		t.Fatalf("unexpected connected: %v", strict.connected)
	}
	if !slices.Equal(strict.disconnected, []string{"abandoned", "sidecar-only"}) {
		t.Fatalf("unexpected disconnected: %v", strict.disconnected)
	}
}

func TestResolveActivityBatchConnectedBeatsDisconnected(t *testing.T) {
	t.Parallel()
	batch := resolveActivityBatch(
		map[string]string{"a": "1700000000"},
		map[string]string{"a": "1700000005"},
		map[string]string{"a": "1700000010", "ha": "1700000010"},
		map[string]string{"ha": "1700000012", "gone": "1700000015"},
	)
	if !batch.Total["a"].Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("unexpected total: %v", batch.Total)
	}
	if !batch.Workspace["a"].Equal(time.Unix(1700000005, 0)) {
		t.Fatalf("unexpected workspace: %v", batch.Workspace)
	}
	slices.Sort(batch.Connected)
	if !slices.Equal(batch.Connected, []string{"a", "ha"}) {
		t.Fatalf("unexpected connected: %v", batch.Connected)
	}
	if _, ok := batch.Disconnected["ha"]; ok {
		t.Fatalf("active connection on another replica must override disconnected: %v", batch.Disconnected)
	}
	if !batch.Disconnected["gone"].Equal(time.Unix(1700000015, 0)) {
		t.Fatalf("unexpected disconnected: %v", batch.Disconnected)
	}
}
