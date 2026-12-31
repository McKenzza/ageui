package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const agentRunHeader = "AgeUI-Agent-Run"
const agentProbeInterval = 30 * time.Second
const agentSwitchDelay = 5 * time.Second

var errAgentChanged = errors.New("agent process changed")
var errAgentUncertain = errors.New("agent did not confirm mutation")
var errNoAgent = errors.New("no compatible Grid Engine agent available")

type agentHTTPError struct {
	op     string
	status int
}

func (e *agentHTTPError) Error() string { return fmt.Sprintf("agent %s: HTTP %d", e.op, e.status) }

type agentRoute struct {
	client      agentClient
	index       int
	prepared    bool
	coordinated bool
	lifetime    context.Context
	cancel      context.CancelFunc
	blocked     atomic.Bool
}

type agentPool struct {
	clients []agentClient
	current atomic.Pointer[agentRoute]
	report  atomic.Pointer[agentReport]
	gate    chan struct{}
	// The gate serializes admission, checkpoint checks and route publication.
	next       time.Time
	root       string
	operations []string
	offset     int64
	boundary   string
}

func newAgentPool(base agentClient, origins []string) *agentPool {
	p := &agentPool{gate: make(chan struct{}, 1)}
	for _, origin := range origins {
		base.origin = origin
		p.clients = append(p.clients, base)
	}
	return p
}

type agentCandidate struct {
	operations []string
	issue      string
	client     agentClient
	health     agentHealth
	root       string
	index      int
}

// Probes use the same TLS transport and scope as commands. The run token
// prevents a restarted process from inheriting admission at the same origin.
func (p *agentPool) probe(ctx context.Context, i int) *agentCandidate {
	ctx, cancel := context.WithTimeout(ctx, agentProbeTimeout)
	defer cancel()
	v := &agentCandidate{client: p.clients[i], index: i, issue: "offline"}
	var headers http.Header
	data, err := v.client.request(ctx, "health", agentRequest{}, 128<<10, &headers)
	// Another HA replica or the agent's own probe may hold the probe slot.
	var status *agentHTTPError
	if errors.As(err, &status) && status.status == http.StatusServiceUnavailable {
		select {
		case <-ctx.Done():
			return v
		case <-time.After(150 * time.Millisecond):
		}
		data, err = v.client.request(ctx, "health", agentRequest{}, 128<<10, &headers)
	}
	h := &v.health
	if err != nil {
		return v
	}
	v.issue = "protocol"
	if headers.Get(agentProtocolHeader) != agentProtocol || json.Unmarshal(data, h) != nil || h.Protocol != agentProtocol {
		return v
	}
	v.issue = "scope"
	if h.Cluster != v.client.cluster || h.Cell != v.client.cell || !agentIDPattern.MatchString(h.ID) || h.RunID == "" || h.RunID != headers.Get(agentRunHeader) {
		return v
	}
	v.issue = "unready"
	if !h.Alive || !h.Ready || !h.Qmaster || h.Accounting != "readable" {
		return v
	}
	v.issue = "mode"
	if h.Coordinated && h.Mode == "standby" {
		// A healthy reserve has no routable snapshot or accounting stream yet.
		v.issue = ""
		return v
	}
	if h.Coordinated && h.Mode != "active" {
		return v
	}
	if h.Mode != "standby" && h.Mode != "passive" && !((i == 0 || h.Coordinated) && h.Mode == "active") {
		return v
	}
	v.issue = "root"
	v.client.runID = h.RunID
	data, err = v.client.request(ctx, "root", agentRequest{}, 4096, &headers)
	if err != nil || json.Unmarshal(data, &v.root) != nil || !filepath.IsAbs(v.root) {
		return v
	}
	v.root = filepath.Clean(v.root)
	v.issue = "protocol"
	version := headers.Get(snapshotHeader)
	if h.Mode == "active" && (version != "1" || !slices.Contains(h.Operations, "snapshot")) || h.Mode != "active" && version != "" {
		return v
	}
	v.issue = "permissions"
	v.operations = slices.DeleteFunc(slices.Clone(h.Operations), func(op string) bool { return op == "snapshot" || op == "refresh" || op == "quotas" })
	if h.Coordinated {
		v.operations = append(v.operations, "coordinated")
	}
	if len(h.WriteActions) > 0 || len(h.WriteQueues) > 0 {
		v.operations = append(v.operations, "policy:"+stateDigest([][]string{h.WriteActions, h.WriteQueues}))
	}
	slices.Sort(v.operations)
	for _, op := range agentOperations {
		// Older v1 agents and installations without qquota remain eligible.
		if op.grant == "" && op.name != "quotas" && !slices.Contains(h.Operations, op.name) {
			return v
		}
	}
	for _, op := range []string{"root", "accounting-stat", "accounting-read", "catalog-queues", "catalog-nodes", "membership"} {
		if !slices.Contains(h.Operations, op) {
			return v
		}
	}
	v.issue = ""
	return v
}

// Compare the last known byte boundary using a freshly opened generation.
// The archive importer independently verifies its persisted checkpoint.
func (p *agentPool) admit(ctx context.Context, v *agentCandidate) bool {
	if v == nil || v.issue != "" || v.health.Coordinated && v.health.Mode != "active" {
		return false
	}
	if v.issue = p.incompatibility(v); v.issue != "" {
		return false
	}
	v.issue = "accounting"
	f, err := v.client.open(ctx, "accounting")
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() < p.offset {
		return false
	}
	old, err := archiveBoundary(f, p.offset)
	if err != nil || old != p.boundary {
		return false
	}
	boundary, err := archiveBoundary(f, info.Size())
	if err != nil {
		return false
	}
	v.issue = ""
	p.root, p.operations, p.offset, p.boundary = v.root, v.operations, info.Size(), boundary
	return true
}

func (p *agentPool) start(ctx context.Context, root string) (*agentRoute, error) {
	if root != "" {
		p.root = filepath.Clean(root)
	}
	return p.selectRoute(ctx, nil, false)
}

func (p *agentPool) selectRoute(parent context.Context, previous *agentRoute, failed bool) (*agentRoute, error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	select {
	case p.gate <- struct{}{}:
		defer func() { <-p.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if current := p.current.Load(); current != previous {
		return current, nil
	}
	if time.Now().Before(p.next) {
		return nil, errNoAgent
	}
	candidates := make([]*agentCandidate, len(p.clients))
	p.next = time.Now().Add(agentSwitchDelay)
	var group sync.WaitGroup
	for i := range p.clients {
		if failed && previous.index == i {
			continue
		}
		group.Go(func() { candidates[i] = p.probe(ctx, i) })
	}
	group.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	defer p.publishReport(candidates, previous, failed)
	p.next = time.Now().Add(agentSwitchDelay)
	for _, v := range candidates {
		if !p.admit(ctx, v) {
			continue
		}
		if previous != nil && previous.index == v.index && previous.client.runID == v.client.runID {
			previous.blocked.Store(false)
			p.next = time.Time{}
			return previous, nil
		}
		lifetime, stop := context.WithCancel(context.Background())
		v.client.buffered = v.health.Buffer != nil
		route := &agentRoute{client: v.client, index: v.index, prepared: v.health.Mode == "active", coordinated: v.health.Coordinated, lifetime: lifetime, cancel: stop}
		p.current.Store(route)
		if previous != nil {
			previous.cancel()
		} else {
			p.next = time.Time{}
		}
		slog.Info("grid_engine_agent_selected", "agent", v.health.ID, "position", v.index+1, "mode", v.health.Mode)
		return route, nil
	}
	if previous != nil && !failed {
		previous.blocked.Store(true)
	}
	return nil, errNoAgent
}

func (p *agentPool) monitor(ctx context.Context) {
	ticker := time.NewTicker(agentProbeInterval)
	defer ticker.Stop()
	check := time.NewTicker(collectorRenewal)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-check.C:
			route := p.current.Load()
			if route == nil || !route.coordinated {
				continue
			}
			// A root request checks tenure without running a Grid Engine probe.
			if !route.blocked.Load() {
				attempt, cancel := context.WithTimeout(ctx, collectorRenewal)
				_, err := route.client.request(attempt, "root", agentRequest{}, 4096, nil)
				cancel()
				if err == nil {
					continue
				}
			}
			_, _ = p.selectRoute(ctx, route, false)
		case <-ticker.C:
			if _, err := p.selectRoute(ctx, p.current.Load(), false); err != nil && ctx.Err() == nil {
				slog.Warn("grid_engine_agent_probe_failed")
			}
		}
	}
}

func agentRead(op string) bool {
	switch op {
	case "root", "catalog-queues", "catalog-nodes", "membership", "health", "live", "snapshot", "accounting-stat":
		return true
	}
	for _, candidate := range agentOperations {
		if candidate.name == op {
			return candidate.grant == ""
		}
	}
	return false
}

func (p *agentPool) request(parent context.Context, op string, in agentRequest, limit int, headers *http.Header) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, gridEngineTimeout)
	defer cancel()
	route := p.current.Load()
	if route == nil || route.blocked.Load() {
		return nil, errNoAgent
	}
	read := agentRead(op)
	attempt := ctx
	if read {
		var stop context.CancelFunc
		attempt, stop = context.WithTimeout(ctx, 4*time.Second)
		defer stop()
	}
	data, err := route.client.request(attempt, op, in, limit, headers)
	if err == nil {
		return data, nil
	}
	// A missing optional client must not move all polling to another agent.
	if op == "quotas" {
		return nil, err
	}
	var status *agentHTTPError
	if errors.As(err, &status) && (status.status < 500 || op == "snapshot" && status.status == 503 && headers != nil && headers.Get(snapshotHeader) == "1") {
		return nil, err
	}
	if !read {
		// A lost response says nothing about whether qmaster applied the command.
		return nil, fmt.Errorf("%w: %w", errAgentUncertain, err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	next, selectionErr := p.selectRoute(ctx, route, true)
	if selectionErr != nil || next == nil || next.blocked.Load() || op == "snapshot" && !next.prepared {
		return nil, err
	}
	return next.client.request(ctx, op, in, limit, headers)
}

// Restart only the affected polling loop. The HA term, locks and
// mutation handlers keep their original lifetimes.
func (g *gridEngine) followAgent(ctx context.Context, work func(context.Context, bool)) {
	if g.remote == nil || g.remote.pool == nil {
		work(ctx, g.prepared)
		return
	}
	for ctx.Err() == nil {
		route := g.remote.pool.current.Load()
		child, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(route.lifetime, cancel)
		work(child, route.prepared)
		stop()
		cancel()
	}
}
