package db

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// The read cache is a process-local cache for deterministic, expensive read
// queries. It is safe to keep in memory because API responses still carry
// "private, no-store": this cache sits behind the HTTP layer and is not a
// shared/CDN cache.
//
// A successful FullScan calls InvalidateReadCache after its transaction
// commits. Failed, canceled or rejected scans never invalidate. Entries are
// also dropped when the database handle is initialized or closed.
const (
	defaultReadCacheTTL        = 60 * time.Second
	defaultReadCacheMaxEntries = 256
	// defaultReadCacheMaxBytes bounds the retained key + JSON payload bytes.
	// One value larger than the whole budget is simply not cached.
	defaultReadCacheMaxBytes = 8 << 20
)

type readCacheEntry struct {
	key       string
	data      []byte
	expiresAt time.Time
}

type readCacheCall struct {
	done chan struct{}
	gen  uint64
}

// readCacheState holds all mutable cache state behind a single mutex. Values
// are stored as JSON bytes so a cache hit always decodes into a fresh object:
// callers can never mutate a slice or map shared with another request.
type readCacheState struct {
	mu       sync.Mutex
	now      func() time.Time
	ttl      time.Duration
	maxBytes int
	// maxEntries is a count cap independent of maxBytes.
	maxEntries int

	entries map[string]*list.Element
	lru     *list.List // front is most recently used
	bytes   int

	// inflight deduplicates concurrent misses for the same key. Waiters never
	// use the leader's context: if the leader is canceled its result is not
	// cached and a waiter with a live context retries the query.
	inflight map[string]*readCacheCall
	// gen is bumped on every invalidation/reset. A computation that started
	// before the bump must not publish its (now stale) result.
	gen uint64

	hits          uint64
	misses        uint64
	invalidations uint64
}

func newReadCache(ttl time.Duration, maxEntries, maxBytes int) *readCacheState {
	return &readCacheState{
		now:        time.Now,
		ttl:        ttl,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		entries:    make(map[string]*list.Element),
		lru:        list.New(),
		inflight:   make(map[string]*readCacheCall),
	}
}

var readCache = newReadCache(defaultReadCacheTTL, defaultReadCacheMaxEntries, defaultReadCacheMaxBytes)

// ReadCacheStats is a point-in-time snapshot of the process-local read cache.
type ReadCacheStats struct {
	Entries       int
	Bytes         int
	Hits          uint64
	Misses        uint64
	Invalidations uint64
}

// GetReadCacheStats returns diagnostics for the process-local read cache.
// Counters accumulate for the lifetime of the process; Entries/Bytes describe
// what is currently retained.
func GetReadCacheStats() ReadCacheStats {
	readCache.mu.Lock()
	defer readCache.mu.Unlock()
	return ReadCacheStats{
		Entries:       len(readCache.entries),
		Bytes:         readCache.bytes,
		Hits:          readCache.hits,
		Misses:        readCache.misses,
		Invalidations: readCache.invalidations,
	}
}

// InvalidateReadCache drops every cached read result and prevents in-flight
// computations that started earlier from publishing stale data. Call it only
// after a write transaction has committed (or when the DB handle changes).
func InvalidateReadCache() {
	readCache.reset()
}

func (c *readCacheState) reset() {
	c.mu.Lock()
	c.gen++
	c.invalidations++
	c.entries = make(map[string]*list.Element)
	c.lru = list.New()
	c.bytes = 0
	// Old leaders still close their own call.done; they only delete their
	// inflight entry if the map still points at that same call.
	c.inflight = make(map[string]*readCacheCall)
	c.mu.Unlock()
}

// getOrCompute returns the cached bytes for key or computes them once for all
// concurrent misses. compute is invoked with the leader's request context.
func (c *readCacheState) getOrCompute(ctx context.Context, key string, compute func(context.Context) ([]byte, error)) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		c.mu.Lock()
		if data, ok := c.getLocked(key); ok {
			c.hits++
			c.mu.Unlock()
			return data, nil
		}
		c.misses++
		if call, ok := c.inflight[key]; ok {
			c.mu.Unlock()
			select {
			case <-call.done:
				// The leader either populated the cache or failed/was
				// canceled. Loop to read the entry or become the new leader.
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &readCacheCall{done: make(chan struct{}), gen: c.gen}
		c.inflight[key] = call
		c.mu.Unlock()

		data, err := compute(ctx)
		if err == nil && ctx.Err() != nil {
			// Do not cache (or return) a result for a request that is already
			// canceled, even if the driver raced with cancellation.
			err = ctx.Err()
		}

		c.mu.Lock()
		if err == nil && call.gen == c.gen {
			c.putLocked(key, data)
		}
		if c.inflight[key] == call {
			delete(c.inflight, key)
		}
		close(call.done)
		c.mu.Unlock()
		return data, err
	}
}

func (c *readCacheState) getLocked(key string) ([]byte, bool) {
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	entry := el.Value.(*readCacheEntry)
	if !c.now().Before(entry.expiresAt) {
		c.removeElementLocked(el)
		return nil, false
	}
	c.lru.MoveToFront(el)
	return entry.data, true
}

func (c *readCacheState) putLocked(key string, data []byte) {
	if c.maxEntries <= 0 || c.ttl <= 0 {
		return
	}
	size := len(key) + len(data)
	if c.maxBytes > 0 && size > c.maxBytes {
		// Keeping one oversized value would force everything else out and
		// still break the memory budget.
		return
	}
	if el, ok := c.entries[key]; ok {
		c.removeElementLocked(el)
	}
	entry := &readCacheEntry{
		key:       key,
		data:      data,
		expiresAt: c.now().Add(c.ttl),
	}
	c.entries[key] = c.lru.PushFront(entry)
	c.bytes += size
	for c.lru.Len() > c.maxEntries || (c.maxBytes > 0 && c.bytes > c.maxBytes) {
		back := c.lru.Back()
		if back == nil {
			break
		}
		c.removeElementLocked(back)
	}
}

func (c *readCacheState) removeElementLocked(el *list.Element) {
	entry := el.Value.(*readCacheEntry)
	delete(c.entries, entry.key)
	c.lru.Remove(el)
	c.bytes -= len(entry.key) + len(entry.data)
}

// readThroughCache wraps a deterministic read query with the process-local
// cache. Errors are never cached. The cached representation is JSON, so the
// value returned to the caller is always an independent copy.
func readThroughCache[T any](ctx context.Context, key string, load func(context.Context) (T, error)) (T, error) {
	var zero T
	data, err := readCache.getOrCompute(ctx, key, func(ctx context.Context) ([]byte, error) {
		value, err := load(ctx)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode read cache %q: %w", key, err)
		}
		return encoded, nil
	})
	if err != nil {
		return zero, err
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return zero, fmt.Errorf("decode read cache %q: %w", key, err)
	}
	return value, nil
}

// Cache keys include every parameter that changes the query result. Strings
// are length-prefixed so a UID containing ':' cannot alias another key.
func readCacheKeyListUsers() string {
	return "list-users:v1"
}

func readCacheKeyUserPosts(uid string, offset, limit int, orderAsc bool) string {
	return fmt.Sprintf("user-posts:v1:%d:%s:%d:%d:%t", len(uid), uid, offset, limit, orderAsc)
}

func readCacheKeyDateIndex(uid string, orderAsc bool) string {
	return fmt.Sprintf("date-index:v1:%d:%s:%t", len(uid), uid, orderAsc)
}

func readCacheKeyTimeline(offset, limit int) string {
	return fmt.Sprintf("timeline:v1:%d:%d", offset, limit)
}
