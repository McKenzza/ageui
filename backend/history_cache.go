package main

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	historyCacheBytes   = 32 << 20
	historyCacheItem    = 2 << 20
	historyCacheEntries = 512
)

type historyCacheKey struct {
	kind   string
	digest [32]byte
}

// Use only validated arguments, never the request, credentials or session.
// Hashing keeps arbitrarily long filter selections out of the retained key.
func cacheKey(kind string, args ...any) historyCacheKey {
	return historyCacheKey{kind, sha256.Sum256([]byte(fmt.Sprintf("%#v", args)))}
}

type historyCache struct {
	mu        sync.Mutex
	entries   map[historyCacheKey]*historyCall
	lru       list.List
	bytes     int
	requests  *prometheus.CounterVec
	evictions prometheus.Counter
}

type historyCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	expires time.Time
	element *list.Element
	data    json.RawMessage
	err     error
}

func (c *historyCache) observe(key historyCacheKey, outcome string) {
	if c.requests != nil {
		c.requests.WithLabelValues(key.kind, outcome).Inc()
	}
}

func (c *historyCache) remove(key historyCacheKey) {
	call := c.entries[key]
	delete(c.entries, key)
	if call.element != nil {
		c.lru.Remove(call.element)
		c.bytes -= cap(call.data)
		if c.evictions != nil {
			c.evictions.Inc()
		}
	}
}

type historyLoader func(context.Context) (any, error)

func encodeHistory(ctx context.Context, load historyLoader) (json.RawMessage, error) {
	value, err := load(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// Encoded values are immutable. Never retain unmarshalled accounting records
// or a request context in an LRU entry.
func (c *historyCache) get(ctx context.Context, key historyCacheKey, ttl time.Duration, load historyLoader) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[historyCacheKey]*historyCall)
	}
	call := c.entries[key]
	if call != nil && call.element != nil {
		if time.Now().Before(call.expires) {
			c.lru.MoveToFront(call.element)
			c.observe(key, "hit")
			c.mu.Unlock()
			return call.data, nil
		}
		c.remove(key)
		call = nil
	}
	if call == nil {
		if len(c.entries) >= historyCacheEntries {
			if c.lru.Len() == 0 {
				c.observe(key, "bypass")
				c.mu.Unlock()
				return encodeHistory(ctx, load)
			}
			c.remove(c.lru.Back().Value.(historyCacheKey))
		}
		c.observe(key, "miss")
		work, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &historyCall{done: make(chan struct{}), cancel: cancel}
		c.entries[key] = call
		go func() {
			defer cancel()
			data, err := encodeHistory(work, load)
			c.mu.Lock()
			defer c.mu.Unlock()
			call.data, call.err = data, err
			call.cancel = nil
			if c.entries[key] == call {
				if err != nil || cap(data) > historyCacheItem || ttl <= 0 {
					delete(c.entries, key)
				} else {
					for c.bytes+cap(data) > historyCacheBytes {
						c.remove(c.lru.Back().Value.(historyCacheKey))
					}
					call.expires = time.Now().Add(ttl)
					call.element = c.lru.PushFront(key)
					c.bytes += cap(data)
				}
			}
			close(call.done)
		}()
	} else {
		c.observe(key, "shared")
	}
	call.waiters++
	c.mu.Unlock()
	select {
	case <-call.done:
		return call.data, call.err
	case <-ctx.Done():
		c.mu.Lock()
		call.waiters--
		if call.waiters == 0 && call.cancel != nil {
			delete(c.entries, key)
			call.cancel()
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

func cachedHistory[T any](ctx context.Context, c *historyCache, key historyCacheKey, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	var result T
	data, err := c.get(ctx, key, ttl, func(work context.Context) (any, error) { return load(work) })
	if err == nil {
		err = json.Unmarshal(data, &result)
	}
	return result, err
}
