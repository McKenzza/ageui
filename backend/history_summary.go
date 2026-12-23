package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Each archive has its own cache. SQL bindings include cluster, snapshot,
// owner (for personal history) and every active filter, but not page size.
type historySummaries struct {
	mu      sync.Mutex
	entries map[string]*historySummaryCall
}

type historySummary struct {
	total, failed int64
}

type historySummaryCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	expires time.Time
	result  historySummary
	err     error
}

func (a *historyArchive) summary(ctx context.Context, where string, args []any, owner string, end int64, f historyFilters) (historySummary, error) {
	query := "SELECT COUNT(*)"
	if !f.countOnly {
		query += ", COUNT(*) FILTER (WHERE failed)"
	}
	query += where
	return a.summaries.get(ctx, fmt.Sprintf("%s:%#v", query, args), func(work context.Context) (historySummary, error) {
		if totals, _, ok, err := a.rollupJobs(work, owner, end, f); ok || err != nil {
			return totals, err
		}
		var s historySummary
		dest := []any{&s.total}
		if !f.countOnly {
			dest = append(dest, &s.failed)
		}
		err := a.db.QueryRowContext(work, query, args...).Scan(dest...)
		return s, err
	})
}

func (c *historySummaries) get(ctx context.Context, key string, load func(context.Context) (historySummary, error)) (historySummary, error) {
	if err := ctx.Err(); err != nil {
		return historySummary{}, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*historySummaryCall)
	}
	call := c.entries[key]
	if call == nil || (!call.expires.IsZero() && time.Now().After(call.expires)) {
		const capacity = 256
		if len(c.entries) >= capacity {
			var oldest string
			var expiry time.Time
			for k, v := range c.entries {
				if !v.expires.IsZero() && (expiry.IsZero() || v.expires.Before(expiry)) {
					oldest, expiry = k, v.expires
				}
			}
			if expiry.IsZero() {
				c.mu.Unlock()
				return load(ctx)
			}
			delete(c.entries, oldest)
		}
		// One client leaving must not cancel another client's query.
		work, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &historySummaryCall{done: make(chan struct{}), cancel: cancel}
		c.entries[key] = call
		go func() {
			defer cancel()
			result, err := load(work)
			c.mu.Lock()
			call.result, call.err = result, err
			call.expires = time.Now().Add(time.Minute)
			if err != nil && c.entries[key] == call {
				delete(c.entries, key)
			}
			close(call.done)
			c.mu.Unlock()
		}()
	}
	call.waiters++
	c.mu.Unlock()
	select {
	case <-call.done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	call.waiters--
	if call.waiters == 0 && call.expires.IsZero() {
		delete(c.entries, key)
		call.cancel()
	}
	c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return historySummary{}, err
	}
	return call.result, call.err
}
