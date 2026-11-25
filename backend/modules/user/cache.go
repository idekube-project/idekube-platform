package user

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

const (
	// AuthzTopic is published whenever cached principals or API tokens may be stale.
	AuthzTopic   = "user.authz"
	authCacheTTL = 15 * time.Second
	authCacheMax = 10_000
)

type cachedPrincipal struct {
	principal *authz.Principal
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

// authCache bounds in-memory caching of active principals and API tokens per replica.
// An epoch counter prevents an in-flight DB read that started before an invalidation
// from populating the cache with stale data after the invalidation runs.
type authCache struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu            sync.RWMutex
	epoch         uint64
	byUserID      map[uuid.UUID]cachedPrincipal
	byTokenDigest map[[32]byte]cachedToken
	userTokens    map[uuid.UUID]map[[32]byte]struct{}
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
		userGroup:     new(singleflight.Group),
		tokenGroup:    new(singleflight.Group),
	}
}

func clonePrincipal(p *authz.Principal) *authz.Principal {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Roles = slices.Clone(p.Roles)
	cp.Session = ""
	cp.Impersonator = nil
	return &cp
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

func (c *authCache) getUser(id uuid.UUID) (*authz.Principal, bool) {
	c.mu.RLock()
	entry, ok := c.byUserID[id]
	c.mu.RUnlock()
	if !ok || !c.now().Before(entry.until) {
		return nil, false
	}
	return clonePrincipal(entry.principal), true
}

func (c *authCache) setUser(id uuid.UUID, p *authz.Principal, startEpoch uint64) {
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

func (c *authCache) loadUser(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, error) {
	if p, ok := c.getUser(id); ok {
		return p, nil
	}
	c.mu.RLock()
	group := c.userGroup
	c.mu.RUnlock()
	v, err, _ := group.Do(id.String(), func() (any, error) {
		if p, ok := c.getUser(id); ok {
			return p, nil
		}
		startEpoch := c.currentEpoch()
		p, err := PrincipalOf(ctx, q, id)
		if err != nil {
			return nil, err
		}
		c.setUser(id, p, startEpoch)
		return p, nil
	})
	if err != nil {
		return nil, err
	}
	return clonePrincipal(v.(*authz.Principal)), nil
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

func (c *authCache) markTokenUsed(digest [32]byte, at time.Time) {
	c.mu.Lock()
	if entry, ok := c.byTokenDigest[digest]; ok {
		cp := at
		entry.usedAt = &cp
		c.byTokenDigest[digest] = entry
	}
	c.mu.Unlock()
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
		entry := cachedToken{
			tokenID:   first.TokenID,
			userID:    first.UserID,
			expiresAt: cloneTimePtr(first.TokenExpiresAt),
			usedAt:    cloneTimePtr(first.TokenUsedAt),
			principal: principalOf(first.UserID, first.Username, grants),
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
	c.userGroup = new(singleflight.Group)
	c.tokenGroup = new(singleflight.Group)
	c.mu.Unlock()
}

// PrincipalCache caches active principals for read-only callers outside Users
// (such as workspace gateway authorization) and clears on AuthzTopic updates.
type PrincipalCache struct {
	cache *authCache
}

// NewPrincipalCache builds a bounded principal cache subscribed to AuthzTopic on b.
func NewPrincipalCache(b *bus.Bus) *PrincipalCache {
	c := &PrincipalCache{cache: newAuthCache(authCacheTTL, authCacheMax)}
	if b != nil {
		b.Subscribe(AuthzTopic, func(context.Context) error {
			c.cache.invalidateAll()
			return nil
		})
	}
	return c
}

// Get resolves an active account's principal, serving from cache when fresh.
func (c *PrincipalCache) Get(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, error) {
	return c.cache.loadUser(ctx, q, id)
}
