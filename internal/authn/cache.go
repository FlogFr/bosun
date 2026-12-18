package authn

import (
	"container/list"
	"sync"
	"time"
)

// tokenCache is a bounded LRU of validated tokens, keyed by the SHA-256 of
// the token, so that the raw token is not kept as a map key.
//
// Spec: AUTHN-024, AUTHN-025
// Decision: container/list from the standard library instead of an LRU
// dependency; one mutex is enough at the request rates of PERF-001.
type tokenCache struct {
	max   int
	mu    sync.Mutex
	order *list.List // front = most recently used
	items map[[32]byte]*list.Element
}

type cacheEntry struct {
	key [32]byte
	id  *Identity
}

func newTokenCache(maxEntries int) *tokenCache {
	return &tokenCache{max: maxEntries, order: list.New(), items: make(map[[32]byte]*list.Element)}
}

// get returns the identity of a cached token that has not expired yet.
func (c *tokenCache) get(key [32]byte, now time.Time) *Identity {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok {
		return nil
	}
	entry := e.Value.(*cacheEntry)
	if !now.Before(entry.id.Expiry) {
		c.order.Remove(e)
		delete(c.items, key)
		return nil
	}
	c.order.MoveToFront(e)
	return entry.id
}

// add caches an identity, evicting the least recently used one when full.
func (c *tokenCache) add(key [32]byte, id *Identity) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		e.Value.(*cacheEntry).id = id
		c.order.MoveToFront(e)
		return
	}
	if c.order.Len() >= c.max {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*cacheEntry).key)
	}
	c.items[key] = c.order.PushFront(&cacheEntry{key: key, id: id})
}

func (c *tokenCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
