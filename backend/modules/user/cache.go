package user

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

const (
	// AuthzTopic is published whenever all cached principals or API tokens may be stale.
	AuthzTopic           = "user.authz"
	authzUserTopic       = "user.authz.user"
	authzStream          = "user.authz"
	authzStreamMaxLen    = 4096
	authzStreamReadBatch = 500
	authCacheTTL         = 15 * time.Second
	authCacheMax         = 10_000
)

type cachedPrincipal struct {
	principal *authz.Principal
	version   int64
	until     time.Time
}

type cachedToken struct {
	tokenID   uuid.UUID
	userID    uuid.UUID
	expiresAt *time.Time
	usedAt    *time.Time
	principal *authz.Principal
	until     time.Time
}

type loadedPrincipal struct {
	principal *authz.Principal
	version   int64
}

// authCache bounds in-memory caching of active principals and API tokens per replica.
// An epoch counter prevents an in-flight DB read that started before an invalidation
// from populating the cache with stale data after the invalidation runs.
type authCache struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	streamMu     sync.Mutex
	lastStreamID string

	mu            sync.RWMutex
	epoch         uint64
	byUserID      map[uuid.UUID]cachedPrincipal
	byTokenDigest map[[32]byte]cachedToken
	userTokens    map[uuid.UUID]map[[32]byte]struct{}
	tokenTouched  map[uuid.UUID]time.Time
	userGroup     *singleflight.Group
	tokenGroup    *singleflight.Group
}

func newAuthCache(ttl time.Duration, maxEntries int) *authCache {
	return &authCache{
		ttl:           ttl,
		maxEntries:    maxEntries,
		now:           time.Now,
		byUserID:      make(map[uuid.UUID]cachedPrincipal),
		byTokenDigest: make(map[[32]byte]cachedToken),
		userTokens:    make(map[uuid.UUID]map[[32]byte]struct{}),
		tokenTouched:  make(map[uuid.UUID]time.Time),
		userGroup:     new(singleflight.Group),
		tokenGroup:    new(singleflight.Group),
	}
}

func latestStreamID(ctx context.Context, b *bus.Bus) string {
	if b == nil || b.Client == nil {
		return "0-0"
	}
	entries, err := b.Client.Do(ctx,
		b.Client.B().Xrevrange().Key(b.StreamKey(authzStream)).End("+").Start("-").Count(1).Build(),
	).AsXRange()
	if err != nil || len(entries) == 0 {
		return "0-0"
	}
	return entries[0].ID
}

func (c *authCache) subscribeBus(b *bus.Bus) {
	if b == nil {
		return
	}
	if b.Client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c.lastStreamID = latestStreamID(ctx, b)
		cancel()
	}
	b.Subscribe(AuthzTopic, func(ctx context.Context) error {
		c.invalidateAll()
		if b.Client != nil {
			c.streamMu.Lock()
			c.lastStreamID = latestStreamID(ctx, b)
			c.streamMu.Unlock()
		}
		return nil
	})
	b.Subscribe(authzUserTopic, func(ctx context.Context) error {
		c.syncStream(ctx, b)
		return nil
	})
}

func (c *authCache) syncStream(ctx context.Context, b *bus.Bus) {
	if b == nil || b.Client == nil {
		c.invalidateAll()
		return
	}
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	after := cmp.Or(c.lastStreamID, "0-0")
	key := b.StreamKey(authzStream)
	res, err := b.Client.Do(ctx,
		b.Client.B().Xread().Count(authzStreamReadBatch).Streams().Key(key).Id(after).Build(),
	).AsXRead()
	if valkey.IsValkeyNil(err) {
		return
	}
	if err != nil {
		c.invalidateAll()
		return
	}
	entries := res[key]
	if len(entries) == 0 {
		return
	}
	if len(entries) >= authzStreamReadBatch {
		c.lastStreamID = cmp.Or(latestStreamID(ctx, b), entries[len(entries)-1].ID)
		c.invalidateAll()
		return
	}
	var all bool
	ids := make([]uuid.UUID, 0, len(entries))
	for _, e := range entries {
		c.lastStreamID = e.ID
		target := e.FieldValues["target"]
		if target == "all" {
			all = true
			continue
		}
		if raw, ok := strings.CutPrefix(target, "user:"); ok {
			if id, err := uuid.Parse(raw); err == nil {
				ids = append(ids, id)
				continue
			}
		}
		all = true
	}
	if all {
		c.invalidateAll()
		return
	}
	for _, id := range ids {
		c.invalidateUser(id)
	}
}

func clonePrincipal(p *authz.Principal) *authz.Principal {
	return p.Clone()
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func (c *authCache) currentEpoch() uint64 {
	c.mu.RLock()
	e := c.epoch
	c.mu.RUnlock()
	return e
}

func (c *authCache) getUser(id uuid.UUID) (*authz.Principal, int64, bool) {
	c.mu.RLock()
	entry, ok := c.byUserID[id]
	c.mu.RUnlock()
	if !ok || !c.now().Before(entry.until) {
		return nil, 0, false
	}
	return clonePrincipal(entry.principal), entry.version, true
}

func (c *authCache) setUser(id uuid.UUID, p *authz.Principal, version int64, startEpoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != startEpoch {
		return
	}
	now := c.now()
	if _, exists := c.byUserID[id]; !exists && len(c.byUserID) >= c.maxEntries {
		c.evictUsersLocked(now)
	}
	c.byUserID[id] = cachedPrincipal{
		principal: clonePrincipal(p),
		version:   version,
		until:     now.Add(c.ttl),
	}
}

func (c *authCache) evictUsersLocked(now time.Time) {
	for id, entry := range c.byUserID {
		if !now.Before(entry.until) {
			delete(c.byUserID, id)
		}
	}
	if len(c.byUserID) < c.maxEntries {
		return
	}
	drop := max(1, c.maxEntries/10)
	for id := range c.byUserID {
		delete(c.byUserID, id)
		drop--
		if drop == 0 {
			break
		}
	}
}

func (c *authCache) loadUserVersion(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, int64, error) {
	if p, version, ok := c.getUser(id); ok {
		return p, version, nil
	}
	c.mu.RLock()
	group := c.userGroup
	c.mu.RUnlock()
	v, err, _ := group.Do(id.String(), func() (any, error) {
		if p, version, ok := c.getUser(id); ok {
			return loadedPrincipal{principal: p, version: version}, nil
		}
		startEpoch := c.currentEpoch()
		p, version, err := PrincipalWithVersion(ctx, q, id)
		if err != nil {
			return nil, err
		}
		c.setUser(id, p, version, startEpoch)
		return loadedPrincipal{principal: p, version: version}, nil
	})
	if err != nil {
		return nil, 0, err
	}
	loaded := v.(loadedPrincipal)
	return clonePrincipal(loaded.principal), loaded.version, nil
}

func (c *authCache) loadUserVersionAtLeast(ctx context.Context, q db.DBTX, id uuid.UUID, minVersion *int64) (*authz.Principal, int64, error) {
	p, version, err := c.loadUserVersion(ctx, q, id)
	if err != nil || minVersion == nil || *minVersion <= version {
		return p, version, err
	}
	// A server-signed credential carries a higher credentials_version than the
	// local cache entry, so this replica is behind the database; reload once.
	c.invalidateUser(id)
	return c.loadUserVersion(ctx, q, id)
}

func (c *authCache) loadUser(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, error) {
	p, _, err := c.loadUserVersion(ctx, q, id)
	return p, err
}

func (c *authCache) getToken(digest [32]byte) (cachedToken, bool) {
	c.mu.RLock()
	entry, ok := c.byTokenDigest[digest]
	c.mu.RUnlock()
	if !ok {
		return cachedToken{}, false
	}
	now := c.now()
	if !now.Before(entry.until) {
		return cachedToken{}, false
	}
	if entry.expiresAt != nil && !entry.expiresAt.After(now) {
		return cachedToken{}, false
	}
	entry.principal = clonePrincipal(entry.principal)
	entry.expiresAt = cloneTimePtr(entry.expiresAt)
	entry.usedAt = cloneTimePtr(entry.usedAt)
	return entry, true
}

func (c *authCache) setToken(digest [32]byte, entry cachedToken, startEpoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != startEpoch {
		return
	}
	now := c.now()
	if _, exists := c.byTokenDigest[digest]; !exists && len(c.byTokenDigest) >= c.maxEntries {
		c.evictTokensLocked(now)
	}
	entry.principal = clonePrincipal(entry.principal)
	entry.expiresAt = cloneTimePtr(entry.expiresAt)
	entry.usedAt = cloneTimePtr(entry.usedAt)
	entry.until = now.Add(c.ttl)
	c.byTokenDigest[digest] = entry
	set := c.userTokens[entry.userID]
	if set == nil {
		set = make(map[[32]byte]struct{})
		c.userTokens[entry.userID] = set
	}
	set[digest] = struct{}{}
}

func (c *authCache) deleteTokenLocked(digest [32]byte, userID uuid.UUID) {
	delete(c.byTokenDigest, digest)
	if set := c.userTokens[userID]; set != nil {
		delete(set, digest)
		if len(set) == 0 {
			delete(c.userTokens, userID)
		}
	}
}

func (c *authCache) evictTokensLocked(now time.Time) {
	for digest, entry := range c.byTokenDigest {
		if !now.Before(entry.until) || (entry.expiresAt != nil && !entry.expiresAt.After(now)) {
			c.deleteTokenLocked(digest, entry.userID)
		}
	}
	if len(c.byTokenDigest) < c.maxEntries {
		return
	}
	drop := max(1, c.maxEntries/10)
	for digest, entry := range c.byTokenDigest {
		c.deleteTokenLocked(digest, entry.userID)
		drop--
		if drop == 0 {
			break
		}
	}
}

// claimTokenTouch returns true at most once per minute per token across both
// cached and fresh (loadTokenLive) authentications so mutating bursts do not
// repeat Valkey HSET/EXPIRE commands while PostgreSQL last_used_at awaits flush.
func (c *authCache) claimTokenTouch(digest [32]byte, tokenID uuid.UUID, dbUsedAt *time.Time, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := dbUsedAt
	if touched, ok := c.tokenTouched[tokenID]; ok && (last == nil || touched.After(*last)) {
		cp := touched
		last = &cp
	}
	if entry, ok := c.byTokenDigest[digest]; ok && entry.usedAt != nil && (last == nil || entry.usedAt.After(*last)) {
		last = entry.usedAt
	}
	if last != nil && now.Sub(*last) <= time.Minute {
		return false
	}
	if _, exists := c.tokenTouched[tokenID]; !exists && len(c.tokenTouched) >= c.maxEntries {
		for id, at := range c.tokenTouched {
			if now.Sub(at) > 2*time.Minute {
				delete(c.tokenTouched, id)
			}
		}
		if len(c.tokenTouched) >= c.maxEntries {
			drop := max(1, c.maxEntries/10)
			for id := range c.tokenTouched {
				delete(c.tokenTouched, id)
				drop--
				if drop == 0 {
					break
				}
			}
		}
	}
	c.tokenTouched[tokenID] = now
	if entry, ok := c.byTokenDigest[digest]; ok {
		cp := now
		entry.usedAt = &cp
		c.byTokenDigest[digest] = entry
	}
	return true
}

func (c *authCache) releaseTokenTouch(tokenID uuid.UUID, at time.Time) {
	c.mu.Lock()
	if cur, ok := c.tokenTouched[tokenID]; ok && cur.Equal(at) {
		delete(c.tokenTouched, tokenID)
	}
	c.mu.Unlock()
}

func (c *authCache) isDelegatedCached(digest [32]byte) bool {
	c.mu.RLock()
	entry, ok := c.byTokenDigest[digest]
	c.mu.RUnlock()
	if !ok {
		return false
	}
	now := c.now()
	if !now.Before(entry.until) || (entry.expiresAt != nil && !entry.expiresAt.After(now)) {
		return false
	}
	return entry.principal != nil && entry.principal.DelegatedSubject
}

func loadTokenLive(ctx context.Context, q db.DBTX, digest [32]byte) (cachedToken, error) {
	rows, err := store.New(q).APITokenOwner(ctx, digest[:])
	if err != nil {
		return cachedToken{}, err
	}
	if len(rows) == 0 {
		return cachedToken{}, apierr.Unauthorized("invalid_token", "invalid or expired token")
	}
	first := rows[0]
	if first.Status != "active" {
		return cachedToken{}, apierr.Unauthorized("account_inactive", "account is not active")
	}
	grants := make([]holding, len(rows))
	for i, row := range rows {
		grants[i] = holding{row.Role, row.Builtin, row.Permissions}
	}
	p := principalOf(first.UserID, first.Username, grants).WithToken(first.TokenPrefix, first.TokenScopes)
	p.TokenID = first.TokenID
	p.DelegatedSubject = first.TokenDelegatedSubject
	p.ClientID = first.TokenClientID
	return cachedToken{
		tokenID:   first.TokenID,
		userID:    first.UserID,
		expiresAt: cloneTimePtr(first.TokenExpiresAt),
		usedAt:    cloneTimePtr(first.TokenUsedAt),
		principal: p,
	}, nil
}

func (c *authCache) loadToken(ctx context.Context, q db.DBTX, digest [32]byte) (cachedToken, error) {
	if entry, ok := c.getToken(digest); ok {
		return entry, nil
	}
	c.mu.RLock()
	group := c.tokenGroup
	c.mu.RUnlock()
	v, err, _ := group.Do(string(digest[:]), func() (any, error) {
		if entry, ok := c.getToken(digest); ok {
			return entry, nil
		}
		startEpoch := c.currentEpoch()
		entry, err := loadTokenLive(ctx, q, digest)
		if err != nil {
			return cachedToken{}, err
		}
		c.setToken(digest, entry, startEpoch)
		return entry, nil
	})
	if err != nil {
		return cachedToken{}, err
	}
	entry := v.(cachedToken)
	entry.principal = clonePrincipal(entry.principal)
	entry.expiresAt = cloneTimePtr(entry.expiresAt)
	entry.usedAt = cloneTimePtr(entry.usedAt)
	return entry, nil
}

func (c *authCache) invalidateUser(id uuid.UUID) {
	c.mu.Lock()
	c.epoch++
	delete(c.byUserID, id)
	c.userGroup.Forget(id.String())
	for digest := range c.userTokens[id] {
		delete(c.byTokenDigest, digest)
	}
	delete(c.userTokens, id)
	c.tokenGroup = new(singleflight.Group)
	c.mu.Unlock()
}

func (c *authCache) invalidateAll() {
	c.mu.Lock()
	c.epoch++
	clear(c.byUserID)
	clear(c.byTokenDigest)
	clear(c.userTokens)
	clear(c.tokenTouched)
	c.userGroup = new(singleflight.Group)
	c.tokenGroup = new(singleflight.Group)
	c.mu.Unlock()
}

// PrincipalCache caches active principals for read-only callers outside Users
// (such as workspace gateway authorization) and handles targeted and global
// invalidations from Valkey.
type PrincipalCache struct {
	cache *authCache
}

// NewPrincipalCache builds a bounded principal cache subscribed to authz invalidations on b.
func NewPrincipalCache(b *bus.Bus) *PrincipalCache {
	c := &PrincipalCache{cache: newAuthCache(authCacheTTL, authCacheMax)}
	c.cache.subscribeBus(b)
	return c
}

// Get resolves an active account's principal, serving from cache when fresh.
func (c *PrincipalCache) Get(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, error) {
	return c.cache.loadUser(ctx, q, id)
}

// GetVersion resolves an active account's principal and its current
// credentials_version, serving both from cache when fresh.
func (c *PrincipalCache) GetVersion(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, int64, error) {
	return c.cache.loadUserVersion(ctx, q, id)
}

// GetVersionMin is like GetVersion, reloading once from q if a signed token's
// credentials_version is already ahead of a lagging local cache entry.
func (c *PrincipalCache) GetVersionMin(ctx context.Context, q db.DBTX, id uuid.UUID, minVersion *int64) (*authz.Principal, int64, error) {
	return c.cache.loadUserVersionAtLeast(ctx, q, id, minVersion)
}
