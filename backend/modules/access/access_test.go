package access

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	wsstore "github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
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

func TestAccessMetaEncodingAndSessionCookiePreservesBinding(t *testing.T) {
	t.Parallel()
	// Legacy empty session claim remains accepted for rolling upgrades.
	legacy, ok := decodeAccessMeta("")
	if !ok || legacy.hasVersion || legacy.sessionID != "" || legacy.ticketID != "" {
		t.Fatalf("legacy decode = (%+v, %v)", legacy, ok)
	}
	// Malformed session claims are rejected.
	for _, bad := range []string{"invalid", "vnotnum|sid", "v1", "v1|sid|jti|extra"} {
		if _, ok := decodeAccessMeta(bad); ok {
			t.Errorf("decodeAccessMeta(%q) unexpectedly succeeded", bad)
		}
	}

	signer := security.NewSigner("test-secret")
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	a := &Access{d: &module.Deps{Signer: signer, Settings: st}}
	account := uuid.New()
	ticket := signer.EncodeClaims(Audience("ws-1"), security.Claims{
		Subject: account.String(),
		Session: encodeAccessMeta(7, "sess-abc", "jti-xyz"),
	}, ticketTTL)

	h, ok := a.holder("ws-1", ticket)
	if !ok || h.account != account || !h.meta.hasVersion || h.meta.credVersion != 7 || h.meta.sessionID != "sess-abc" || h.meta.ticketID != "jti-xyz" {
		t.Fatalf("holder(ticket) = (%+v, %v)", h, ok)
	}

	cookie := a.session(workspace.Workspace{Workspace: wsstore.Workspace{ID: "ws-1"}}, account, h.meta)
	sessionHeld, ok := a.holder("ws-1", cookie.Value)
	if !ok || !sessionHeld.meta.hasVersion || sessionHeld.meta.credVersion != 7 || sessionHeld.meta.sessionID != "sess-abc" || sessionHeld.meta.ticketID != "" {
		t.Fatalf("holder(cookie) = (%+v, %v), want credVersion=7 sid=sess-abc jti=''", sessionHeld, ok)
	}
}

func TestChunkForgetArgs(t *testing.T) {
	t.Parallel()
	seen := make(map[string]string, 1205)
	for i := range 1205 {
		seen[fmt.Sprintf("ws-%04d", i)] = "1700000000"
	}
	chunks := chunkForgetArgs(seen, 500)
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}
	totalArgs := 0
	for _, c := range chunks {
		if len(c) > 1000 || len(c)%2 != 0 {
			t.Fatalf("invalid chunk length %d", len(c))
		}
		totalArgs += len(c)
	}
	if totalArgs != 2410 {
		t.Fatalf("totalArgs = %d, want 2410", totalArgs)
	}
}
