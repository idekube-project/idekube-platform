package crypto

import (
	"crypto/cipher"
	"sync"
	"time"
)

type dekCacheKey struct {
	kekVersion string
	wrappedDEK string
}

type dekCacheEntry struct {
	aead      cipher.AEAD
	expiresAt time.Time
}

// dekCache keeps unwrapped DEKs as ready ciphers, never as raw key bytes. An entry lives for ttl from the moment the
// KeyProvider produced it; hits do not extend it, so no DEK outlives ttl in memory even while the provider is down.
type dekCache struct {
	ttl time.Duration

	mu        sync.Mutex
	entries   map[dekCacheKey]dekCacheEntry
	lastSweep time.Time
}

func newDEKCache(ttl time.Duration) *dekCache {
	return &dekCache{ttl: ttl, entries: map[dekCacheKey]dekCacheEntry{}}
}

func (c *dekCache) get(key dekCacheKey, now time.Time) (cipher.AEAD, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.aead, true
}

func (c *dekCache) put(key dekCacheKey, aead cipher.AEAD, now time.Time) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.lastSweep) >= c.ttl {
		for k, entry := range c.entries {
			if !now.Before(entry.expiresAt) {
				delete(c.entries, k)
			}
		}
		c.lastSweep = now
	}
	c.entries[key] = dekCacheEntry{aead: aead, expiresAt: now.Add(c.ttl)}
}

func (c *dekCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
