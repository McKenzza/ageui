package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"ageui/internal/gridengine"
)

type queueHostMembership = gridengine.QueueHostMembership

type queueHostCache struct {
	remote     *agentClient
	revision   uint64
	mu         sync.RWMutex
	membership map[string]queueHostMembership
	stale      bool
}

func (cache *queueHostCache) refresh(ctx context.Context, root, cell string) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		var membership map[string]queueHostMembership
		var err error
		if cache.remote != nil {
			err = cache.remote.get(ctx, "membership", &membership)
		} else {
			membership, err = gridengine.ReadQueueHostMembership(root, cell)
		}
		cache.mu.Lock()
		cache.revision++
		cache.stale = err != nil
		if err == nil {
			cache.membership = membership
		}
		cache.mu.Unlock()
		if err != nil {
			slog.WarnContext(ctx, "grid_engine_queue_hosts_unavailable", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (cache *queueHostCache) lookup(queue string) (queueHostMembership, bool) {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	membership, found := cache.membership[queue]
	membership.Stale = cache.stale
	return membership, found
}
