package main

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ageui/internal/gridengine"
)

const nodeRefreshInterval = time.Minute

var nodeResourceNames = gridengine.NodeQueryResources("", nil)

func (g *gridEngine) discoverNodeResources(ctx context.Context, extras []string) []string {
	ctx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), "-sc")
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := g.output(ctx, cmd)
	if err != nil {
		slog.InfoContext(ctx, "grid_engine_complex_catalog_unavailable", "error", err)
		output = nil
	}
	return gridengine.NodeQueryResources(string(output), extras)
}

type nodeStatus = gridengine.NodeStatus
type nodeQueue = gridengine.NodeQueue
type nodeResource = gridengine.NodeResource
type nodeTopology = gridengine.NodeTopology

func (g *gridEngine) nodeStatus(ctx context.Context, resources, extraComplexes []string) ([]nodeStatus, error) {
	query := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qhost"), "-xml", "-q", "-F", strings.Join(resources, ","))
	query.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := g.output(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("run Grid Engine qhost: %w", err)
	}
	return gridengine.ParseNodeStatus(output, extraComplexes)
}

type nodeStatusSnapshot struct {
	Nodes          []nodeStatus `json:"nodes"`
	UpdatedAt      *time.Time   `json:"updated_at"`
	Stale          bool         `json:"stale"`
	ExtraComplexes []string     `json:"extra_complexes,omitempty"`
}

type nodeStatusCache struct {
	mu               sync.RWMutex
	snapshot         nodeStatusSnapshot
	queueResources   map[string]queueResources
	totalQueueMemory queueMemory
}

func (cache *nodeStatusCache) refresh(ctx context.Context, engine *gridEngine, extraComplexes []string, collect func(context.Context, time.Time, []nodeStatus), events *eventFeed) {
	resources := engine.discoverNodeResources(ctx, extraComplexes)
	ticker := time.NewTicker(nodeRefreshInterval)
	defer ticker.Stop()
	for {
		started := time.Now()
		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		nodes, err := engine.nodeStatus(queryCtx, resources, extraComplexes)
		cancel()
		if ctx.Err() != nil {
			return
		}
		cache.record(nodes, err)
		if ctx.Err() == nil {
			events.observe(ctx, time.Now(), "qhost", nodes, err)
		}
		if err != nil {
			slog.WarnContext(ctx, "grid_engine_node_status_failed", "error", err)
		} else if collect != nil {
			collect(ctx, started, nodes)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (cache *nodeStatusCache) record(nodes []nodeStatus, err error) {
	cache.recordAt(nodes, err, time.Now().UTC(), false)
}

func (cache *nodeStatusCache) recordAt(nodes []nodeStatus, err error, now time.Time, stale bool) {
	var resources map[string]queueResources
	var total queueMemory
	if err == nil {
		resources, total = summarizeQueueResources(nodes)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err != nil {
		cache.snapshot.Stale = true
		return
	}
	cache.snapshot = nodeStatusSnapshot{Stale: stale, Nodes: nodes, UpdatedAt: &now}
	cache.queueResources, cache.totalQueueMemory = resources, total
}

func (cache *nodeStatusCache) resourcesForQueues() (map[string]queueResources, queueMemory) {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	total := cache.totalQueueMemory
	total.Stale = cache.snapshot.Stale
	return cache.queueResources, total
}

func (cache *nodeStatusCache) current(configured []string) nodeStatusSnapshot {
	cache.mu.RLock()
	snapshot := cache.snapshot
	cache.mu.RUnlock()
	if snapshot.UpdatedAt != nil {
		return snapshot
	}
	// The spool still provides a catalog before the first successful qhost poll.
	snapshot.Nodes = make([]nodeStatus, 0, len(configured))
	for _, name := range configured {
		snapshot.Nodes = append(snapshot.Nodes, nodeStatus{Name: name, Queues: []nodeQueue{}})
	}
	return snapshot
}

func (g *gridEngine) drainNodes(ctx context.Context) ([]nodeStatus, error) {
	return g.nodesWithJobs(ctx, "")
}

func (g *gridEngine) nodesWithJobs(ctx context.Context, host string) ([]nodeStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	args := []string{"-xml", "-q", "-j"}
	if host != "" {
		args = append(args, "-h", host)
	}
	query := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qhost"), args...)
	query.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := g.output(ctx, query)
	if err != nil {
		return nil, err
	}
	return gridengine.ParseNodeStatus(output, nil)
}
