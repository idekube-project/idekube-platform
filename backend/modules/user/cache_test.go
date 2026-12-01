package user

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
)

type fakeRows struct {
	pgx.Rows
	rows [][]any
	idx  int
}

func (r *fakeRows) Close()     {}
func (r *fakeRows) Err() error { return nil }
func (r *fakeRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("scan count mismatch: got %d, want %d", len(dest), len(row))
	}
	for i := range dest {
		switch d := dest[i].(type) {
		case *uuid.UUID:
			*d = row[i].(uuid.UUID)
		case *string:
			*d = row[i].(string)
		case *int64:
			*d = row[i].(int64)
		case **string:
			*d = row[i].(*string)
		case *bool:
			*d = row[i].(bool)
		case **bool:
			*d = row[i].(*bool)
		case *[]string:
			*d = row[i].([]string)
		case **time.Time:
			*d = row[i].(*time.Time)
		default:
			return fmt.Errorf("unsupported scan type %T", dest[i])
		}
	}
	return nil
}

type fakeDB struct {
	queryFn func(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (f *fakeDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (f *fakeDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return f.queryFn(ctx, sql, args...)
}

func (f *fakeDB) QueryRow(context.Context, string, ...any) pgx.Row {
	panic("unexpected QueryRow")
}

func TestAuthCacheUserCoalescingCloningAndInvalidation(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	cache := newAuthCache(15*time.Second, 100)
	cache.now = func() time.Time { return now }

	userID := uuid.New()
	var queries atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	q := &fakeDB{
		queryFn: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			if queries.Add(1) == 1 {
				started <- struct{}{}
				<-release
			}
			return &fakeRows{rows: [][]any{{
				userID, "alice", "active", int64(3), new("custom"), new(false), []string{"user:read"},
			}}}, nil
		},
	}

	const workers = 16
	results := make([]*authz.Principal, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			p, err := cache.loadUser(t.Context(), q, userID)
			if err != nil {
				t.Errorf("loadUser failed: %v", err)
				return
			}
			// Mutate per-request fields on the returned clone to verify isolation under -race.
			p.Session = fmt.Sprintf("sess-%d", i)
			p.Impersonator = &authz.Impersonator{ID: uuid.New(), Username: "admin"}
			p.Roles[0] = "tampered"
			results[i] = p
		})
	}
	<-started
	close(release)
	wg.Wait()

	if got := queries.Load(); got != 1 {
		t.Fatalf("expected singleflight to coalesce into 1 query, got %d", got)
	}

	// Cached hit returns an untampered clone without querying DB again.
	p, err := cache.loadUser(t.Context(), q, userID)
	if err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 1 {
		t.Fatalf("expected cache hit, got %d queries", queries.Load())
	}
	if p.Session != "" || p.Impersonator != nil || len(p.Roles) != 1 || p.Roles[0] != "custom" || !p.Can("user:read") {
		t.Fatalf("cached principal was mutated or wrong: %+v", p)
	}

	// Invalidation forces reload on next read.
	cache.invalidateUser(userID)
	if _, err := cache.loadUser(t.Context(), q, userID); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 2 {
		t.Fatalf("expected reload after invalidateUser, got %d queries", queries.Load())
	}

	// TTL expiration forces reload.
	now = now.Add(16 * time.Second)
	if _, err := cache.loadUser(t.Context(), q, userID); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 3 {
		t.Fatalf("expected reload after TTL expiry, got %d queries", queries.Load())
	}
}

func TestAuthCachePreventsStaleFillAcrossInvalidation(t *testing.T) {
	t.Parallel()
	cache := newAuthCache(15*time.Second, 100)
	userID := uuid.New()
	inFlight := make(chan struct{})
	release := make(chan struct{})
	var queries atomic.Int32

	q := &fakeDB{
		queryFn: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			n := queries.Add(1)
			if n == 1 {
				close(inFlight)
				<-release
				return &fakeRows{rows: [][]any{{
					userID, "alice", "active", int64(1), new("old_role"), new(false), []string{"user:write"},
				}}}, nil
			}
			return &fakeRows{rows: [][]any{{
				userID, "alice", "active", int64(2), new("new_role"), new(false), []string{"user:read"},
			}}}, nil
		},
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = cache.loadUser(t.Context(), q, userID)
	})
	<-inFlight
	cache.invalidateUser(userID)
	close(release)
	wg.Wait()

	// Because invalidation happened while load #1 was in flight, cache must not
	// retain old_role; next call reloads new_role.
	p, err := cache.loadUser(t.Context(), q, userID)
	if err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 2 || len(p.Roles) != 1 || p.Roles[0] != "new_role" {
		t.Fatalf("expected fresh load with new_role, got queries=%d roles=%v", queries.Load(), p.Roles)
	}
}

func TestAuthCacheTokenExpiryAndPerUserInvalidation(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	cache := newAuthCache(15*time.Second, 100)
	cache.now = func() time.Time { return now }

	userA, userB := uuid.New(), uuid.New()
	tokenA, tokenB := uuid.New(), uuid.New()
	var digestA, digestB [32]byte
	digestA[0], digestB[0] = 1, 2
	expA := now.Add(5 * time.Second)
	var queries atomic.Int32

	q := &fakeDB{
		queryFn: func(_ context.Context, _ string, args ...any) (pgx.Rows, error) {
			queries.Add(1)
			hash := args[0].([]byte)
			if hash[0] == 1 {
				if !expA.After(now) {
					return &fakeRows{}, nil
				}
				return &fakeRows{rows: [][]any{{
					tokenA, "idk_aaaaaaaa", []string{"workspaces:read"}, &expA, (*time.Time)(nil), true, "canvas-lms", userA, "alice", "active", new("user"), new(true), []string{},
				}}}, nil
			}
			return &fakeRows{rows: [][]any{{
				tokenB, "idk_bbbbbbbb", []string{}, (*time.Time)(nil), (*time.Time)(nil), false, "", userB, "bob", "active", new("user"), new(true), []string{},
			}}}, nil
		},
	}

	if _, err := cache.loadToken(t.Context(), q, digestA); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.loadToken(t.Context(), q, digestB); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 2 {
		t.Fatalf("expected 2 initial loads, got %d", queries.Load())
	}

	// Both hit cache while valid.
	if _, err := cache.loadToken(t.Context(), q, digestA); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.loadToken(t.Context(), q, digestB); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 2 {
		t.Fatalf("expected cache hits, got %d queries", queries.Load())
	}

	// Token A expires at +6s even though cache TTL is 15s: must reject immediately.
	now = now.Add(6 * time.Second)
	if _, err := cache.loadToken(t.Context(), q, digestA); err == nil {
		t.Fatal("expected expired API token to be rejected")
	}

	// Token B still hits cache until invalidated for userB.
	before := queries.Load()
	if _, err := cache.loadToken(t.Context(), q, digestB); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != before {
		t.Fatalf("expected token B cache hit")
	}
	cache.invalidateUser(userB)
	if _, err := cache.loadToken(t.Context(), q, digestB); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != before+1 {
		t.Fatalf("expected token B reload after invalidateUser")
	}
}

func TestAuthCacheBoundsSize(t *testing.T) {
	t.Parallel()
	cache := newAuthCache(15*time.Second, 20)
	for i := range 50 {
		id := uuid.New()
		p := authz.NewPrincipal(id, fmt.Sprintf("u%d", i), []string{"user"}, nil)
		cache.setUser(id, p, 1, cache.currentEpoch())
		var digest [32]byte
		digest[0] = byte(i)
		cache.setToken(digest, cachedToken{
			tokenID:   uuid.New(),
			userID:    id,
			principal: p,
		}, cache.currentEpoch())
	}
	cache.mu.RLock()
	users, tokens := len(cache.byUserID), len(cache.byTokenDigest)
	cache.mu.RUnlock()
	if users > 20 || tokens > 20 {
		t.Fatalf("cache exceeded bound 20: users=%d tokens=%d", users, tokens)
	}
}

func TestLoadTokenLiveThrottlesTouchAndPopulatesDelegatedFlags(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	cache := newAuthCache(15*time.Second, 100)
	cache.now = func() time.Time { return now }

	userID, tokenID := uuid.New(), uuid.New()
	var digest [32]byte
	digest[0] = 9
	q := &fakeDB{
		queryFn: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &fakeRows{rows: [][]any{{
				tokenID, "idk_svc12345", []string{"workspaces:write"}, (*time.Time)(nil), (*time.Time)(nil), true, "canvas-lms",
				userID, "svc", "active", new("user"), new(true), []string{},
			}}}, nil
		},
	}

	entry, err := cache.loadToken(t.Context(), q, digest)
	if err != nil {
		t.Fatal(err)
	}
	if !entry.principal.DelegatedSubject || entry.principal.ClientID != "canvas-lms" {
		t.Fatalf("delegated flags not loaded: %+v", entry.principal)
	}
	if !cache.isDelegatedCached(digest) {
		t.Fatal("expected isDelegatedCached == true after loadToken")
	}

	// First touch claims; repeated fresh loadTokenLive checks within 1 minute are throttled.
	if !cache.claimTokenTouch(digest, tokenID, nil, now) {
		t.Fatal("first claimTokenTouch should succeed")
	}
	for range 5 {
		if cache.claimTokenTouch(digest, tokenID, nil, now.Add(30*time.Second)) {
			t.Fatal("repeated claimTokenTouch within 1 minute must be throttled even when DB usedAt is nil")
		}
	}
	// After 1 minute passes, touch is allowed once again.
	if !cache.claimTokenTouch(digest, tokenID, nil, now.Add(61*time.Second)) {
		t.Fatal("claimTokenTouch after 61s should succeed")
	}
	if cache.claimTokenTouch(digest, tokenID, nil, now.Add(62*time.Second)) {
		t.Fatal("second claimTokenTouch at 62s should be throttled")
	}
}
