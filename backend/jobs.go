package main

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	jobsRefreshInterval = 30 * time.Second
	gridEngineTimeout   = 10 * time.Second
)

type job struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Queue  *string `json:"queue"`
	Slots  int     `json:"slots"`
}

type jobCache struct {
	mu      sync.RWMutex
	byOwner map[string][]job
	stale   bool
}

func (c *jobCache) forOwner(owner string) ([]job, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	jobs := c.byOwner[owner]
	if jobs == nil {
		return []job{}, c.stale
	}
	return jobs, c.stale
}

func (c *jobCache) refreshInBackground(ctx context.Context, engine *gridEngine, logger *slog.Logger) {
	ticker := time.NewTicker(jobsRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		jobs, err := engine.jobs(queryCtx)
		cancel()

		c.mu.Lock()
		c.stale = err != nil
		if err == nil {
			c.byOwner = jobs
		}
		c.mu.Unlock()

		if err != nil {
			logger.Warn("grid_engine_refresh_failed", "error", err)
		}
	}
}
