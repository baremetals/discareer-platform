package cms

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

type cacheEntry struct {
	raw        []byte // JSON-encoded Sanity result payload (nil means cached negative/null hit)
	isNil      bool
	insertedAt time.Time
	expiresAt  time.Time
}

type inflightCall struct {
	done  chan struct{}
	raw   []byte
	isNil bool
	err   error
}

type ttlCache struct {
	mu         sync.Mutex
	entries    map[string]cacheEntry
	inflight   map[string]*inflightCall
	maxEntries int
	negTTL     time.Duration
	nowFn      func() time.Time
}

func newTTLCache(maxEntries int, negTTL time.Duration, nowFn func() time.Time) *ttlCache {
	if maxEntries <= 0 {
		maxEntries = 256
	}
	if negTTL <= 0 {
		negTTL = 60 * time.Second
	}
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &ttlCache{
		entries:    make(map[string]cacheEntry, maxEntries),
		inflight:   make(map[string]*inflightCall),
		maxEntries: maxEntries,
		negTTL:     negTTL,
		nowFn:      nowFn,
	}
}

// getOrFetch returns a fresh cached entry or coalesces concurrent callers onto a single fetch.
// Fetch runs with context.WithoutCancel(ctx) + fetchTimeout so a cancelled caller cannot abort
// sibling waiters, while each waiter still honors its own ctx.Done().
func (c *ttlCache) getOrFetch(
	ctx context.Context,
	key string,
	ttl time.Duration,
	fetchTimeout time.Duration,
	fetch func(fetchCtx context.Context) (raw []byte, isNil bool, err error),
) ([]byte, bool, error) {
	now := c.nowFn()

	c.mu.Lock()
	var staleEntry *cacheEntry
	if ent, ok := c.entries[key]; ok {
		if now.Before(ent.expiresAt) {
			cp := cloneBytes(ent.raw)
			isNil := ent.isNil
			c.mu.Unlock()
			return cp, isNil, nil
		}
		eCopy := ent
		staleEntry = &eCopy
	}

	if call, running := c.inflight[key]; running {
		c.mu.Unlock()
		return c.waitForCall(ctx, key, call, staleEntry)
	}

	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	go func() {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
		defer cancel()

		raw, isNil, err := fetch(fetchCtx)

		c.mu.Lock()
		delete(c.inflight, key)
		if err == nil {
			entryTTL := ttl
			if isNil {
				entryTTL = c.negTTL
			}
			c.putLocked(key, cloneBytes(raw), isNil, entryTTL)
		}
		call.raw = cloneBytes(raw)
		call.isNil = isNil
		call.err = err
		close(call.done)
		c.mu.Unlock()
	}()

	return c.waitForCall(ctx, key, call, staleEntry)
}

func (c *ttlCache) waitForCall(ctx context.Context, key string, call *inflightCall, stale *cacheEntry) ([]byte, bool, error) {
	select {
	case <-call.done:
		if call.err != nil {
			if stale != nil {
				slog.Warn("cms upstream error; serving stale cached entry", "key", key, "err", call.err)
				return cloneBytes(stale.raw), stale.isNil, nil
			}
			return nil, false, call.err
		}
		return cloneBytes(call.raw), call.isNil, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

func (c *ttlCache) putLocked(key string, raw []byte, isNil bool, ttl time.Duration) {
	now := c.nowFn()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		// 1. Evict expired entries first
		for k, ent := range c.entries {
			if !now.Before(ent.expiresAt) {
				delete(c.entries, k)
			}
		}
		// 2. If still at capacity, deterministically evict oldest insertedAt (tie-break by key)
		if len(c.entries) >= c.maxEntries {
			var oldestKey string
			var oldestTime time.Time
			first := true
			for k, ent := range c.entries {
				if first || ent.insertedAt.Before(oldestTime) || (ent.insertedAt.Equal(oldestTime) && k < oldestKey) {
					oldestKey = k
					oldestTime = ent.insertedAt
					first = false
				}
			}
			if oldestKey != "" {
				delete(c.entries, oldestKey)
			}
		}
	}
	c.entries[key] = cacheEntry{
		raw:        raw,
		isNil:      isNil,
		insertedAt: now,
		expiresAt:  now.Add(ttl),
	}
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
