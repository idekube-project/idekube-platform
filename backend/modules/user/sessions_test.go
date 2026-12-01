package user

import (
	"cmp"
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/security"
)

func testValkeyBus(t *testing.T) *bus.Bus {
	t.Helper()
	valkeyURL := cmp.Or(os.Getenv("IDEKUBE_TEST_VALKEY_URL"), "valkey://127.0.0.1:6379/15")
	b, err := bus.Open(valkeyURL, "test-user-"+strings.ReplaceAll(uuid.NewString(), "-", ""))
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	if err := b.Client.Do(t.Context(), b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(b.Close)
	return b
}

func TestSessionsActiveCapPruningAndPipelinedListRevokeAll(t *testing.T) {
	b := testValkeyBus(t)
	signer := security.NewSigner("session-test-secret")
	sessions := NewSessions(b, signer)
	userID := uuid.New()

	// Issue more than maxSessionsPerUser sessions and verify oldest are evicted.
	type issued struct {
		token string
		id    string
	}
	var all []issued
	for range maxSessionsPerUser + 5 {
		tok, sid, err := sessions.Issue(t.Context(), userID, 1, "", "password", time.Hour)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		all = append(all, issued{token: tok, id: sid})
	}

	listed, err := sessions.List(t.Context(), userID, all[len(all)-1].id)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != maxSessionsPerUser {
		t.Fatalf("len(List) = %d, want %d", len(listed), maxSessionsPerUser)
	}

	// Verify active status reflects live vs evicted sessions.
	activeCount := 0
	for _, s := range all {
		ok, err := sessions.Active(t.Context(), userID, s.id)
		if err != nil {
			t.Fatalf("Active(%s): %v", s.id, err)
		}
		if ok {
			activeCount++
		}
	}
	if activeCount != maxSessionsPerUser {
		t.Fatalf("activeCount = %d, want %d", activeCount, maxSessionsPerUser)
	}
	if ok, err := sessions.Active(t.Context(), userID, ""); err != nil || ok {
		t.Fatalf("Active(empty) = (%v, %v), want (false, nil)", ok, err)
	}

	// RevokeAll keeps only the specified session.
	keep := all[len(all)-1].id
	if err := sessions.RevokeAll(t.Context(), userID, keep); err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	listed, err = sessions.List(t.Context(), userID, keep)
	if err != nil {
		t.Fatalf("List after RevokeAll: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != keep || !listed[0].Current {
		t.Fatalf("after RevokeAll got %+v, want only %s", listed, keep)
	}
	if ok, err := sessions.Active(t.Context(), userID, keep); err != nil || !ok {
		t.Fatalf("kept session active = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestSessionsRotateGraceRetryAcrossKeyRotation(t *testing.T) {
	b := testValkeyBus(t)
	s1 := NewSessions(b, security.NewSigner("old-secret"))
	s2 := NewSessions(b, security.NewSigner("new-secret", "old-secret"))
	userID := uuid.New()

	r1, sid, err := s1.Issue(t.Context(), userID, 1, "", "password", time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	first, ok, err := s1.Rotate(t.Context(), r1, time.Hour)
	if err != nil || !ok {
		t.Fatalf("first Rotate: ok=%v err=%v", ok, err)
	}

	// Simulate key rotation during the 60s grace window: retrying r1 on s2 must
	// recover the exact same successor token sealed under old-secret.
	retry, ok, err := s2.Rotate(t.Context(), r1, time.Hour)
	if err != nil || !ok {
		t.Fatalf("retry Rotate after key rotation: ok=%v err=%v", ok, err)
	}
	if retry.Refresh != first.Refresh || retry.Session != sid {
		t.Fatalf("retry returned %+v, want refresh=%q session=%q", retry, first.Refresh, sid)
	}

	// The recovered successor must itself rotate cleanly under the new key.
	next, ok, err := s2.Rotate(t.Context(), retry.Refresh, time.Hour)
	if err != nil || !ok || next.Refresh == retry.Refresh {
		t.Fatalf("subsequent Rotate: ok=%v err=%v next=%+v", ok, err, next)
	}
}

func TestTargetedAuthzInvalidationOnlyEvictsAffectedUser(t *testing.T) {
	b := testValkeyBus(t)
	userA, userB := uuid.New(), uuid.New()
	var queriesA, queriesB atomic.Int32
	q := &fakeDB{
		queryFn: func(_ context.Context, _ string, args ...any) (pgx.Rows, error) {
			id := args[0].(uuid.UUID)
			if id == userA {
				queriesA.Add(1)
				return &fakeRows{rows: [][]any{{userA, "alice", "active", int64(5), new("user"), new(true), []string{}}}}, nil
			}
			queriesB.Add(1)
			return &fakeRows{rows: [][]any{{userB, "bob", "active", int64(7), new("user"), new(true), []string{}}}}, nil
		},
	}

	pc := NewPrincipalCache(b)
	pA, verA, err := pc.GetVersion(t.Context(), q, userA)
	if err != nil || pA.Username != "alice" || verA != 5 {
		t.Fatalf("GetVersion(A) = (%+v, %d, %v)", pA, verA, err)
	}
	pB, verB, err := pc.GetVersion(t.Context(), q, userB)
	if err != nil || pB.Username != "bob" || verB != 7 {
		t.Fatalf("GetVersion(B) = (%+v, %d, %v)", pB, verB, err)
	}

	// Publish targeted invalidation for userB only.
	if _, err := b.StreamAdd(t.Context(), authzStream, authzStreamMaxLen, map[string]string{"target": "user:" + userB.String()}); err != nil {
		t.Fatalf("StreamAdd: %v", err)
	}
	pc.cache.syncStream(t.Context(), b)

	// User A must stay cached (no second DB query), while User B reloads.
	if _, err := pc.Get(t.Context(), q, userA); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.Get(t.Context(), q, userB); err != nil {
		t.Fatal(err)
	}
	if queriesA.Load() != 1 || queriesB.Load() != 2 {
		t.Fatalf("queries A=%d B=%d, want 1 and 2", queriesA.Load(), queriesB.Load())
	}

	// Global invalidation ("all") evicts both.
	if _, err := b.StreamAdd(t.Context(), authzStream, authzStreamMaxLen, map[string]string{"target": "all"}); err != nil {
		t.Fatalf("StreamAdd all: %v", err)
	}
	pc.cache.syncStream(t.Context(), b)
	if _, err := pc.Get(t.Context(), q, userA); err != nil {
		t.Fatal(err)
	}
	if queriesA.Load() != 2 {
		t.Fatalf("expected userA reload after target=all, got %d", queriesA.Load())
	}
	_ = authz.Default
}

func TestSessionsVerifySingleLuaRTT(t *testing.T) {
	b := testValkeyBus(t)
	signer := security.NewSigner("verify-lua-secret")
	sessions := NewSessions(b, signer)
	userID := uuid.New()
	ctx := t.Context()

	_, sid, err := sessions.Issue(ctx, userID, 1, "", "password", time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	v1, v2 := int64(1), int64(2)

	// Matching version passes.
	if ok, err := sessions.Verify(ctx, userID, sid, 1, &v1, false); err != nil || !ok {
		t.Fatalf("Verify(live=1, claim=1) = (%v, %v), want (true, nil)", ok, err)
	}
	// Wrong liveVersion fails.
	if ok, err := sessions.Verify(ctx, userID, sid, 2, &v2, false); err != nil || ok {
		t.Fatalf("Verify(live=2) before Keep = (%v, %v), want (false, nil)", ok, err)
	}
	// After Keep(v2), claim=v1 passes ONLY when allowKept=true.
	if err := sessions.Keep(ctx, userID, sid, 2); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if ok, err := sessions.Verify(ctx, userID, sid, 2, &v1, false); err != nil || ok {
		t.Fatalf("Verify(kept, allowKept=false) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := sessions.Verify(ctx, userID, sid, 2, &v1, true); err != nil || !ok {
		t.Fatalf("Verify(kept, allowKept=true) = (%v, %v), want (true, nil)", ok, err)
	}
	// Revoking session fails immediately.
	if _, err := sessions.Revoke(ctx, userID, sid); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if ok, err := sessions.Verify(ctx, userID, sid, 2, &v2, true); err != nil || ok {
		t.Fatalf("Verify after Revoke = (%v, %v), want (false, nil)", ok, err)
	}
}
