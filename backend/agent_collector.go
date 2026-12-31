package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var collectionDefaults = map[string]time.Duration{
	"jobs":  30 * time.Second,
	"nodes": time.Minute, "usage": time.Minute, "roles": time.Minute,
	"queues": 5 * time.Minute, "groups": 5 * time.Minute, "resources": 5 * time.Minute,
}

type collectorConfig struct {
	mode      string
	intervals map[string]time.Duration
	extras    []string
}

func registerCollectors(f *flag.FlagSet) func() (collectorConfig, error) {
	mode := f.String("collector-mode", envDefault("AGEUI_COLLECTOR_MODE", "passive"), "Grid Engine collector: passive, active, standby or coordinated")
	extras := f.String("node-extra-complexes", os.Getenv("AGEUI_NODE_EXTRA_COMPLEXES"), "Additional qhost resources")
	raw := make(map[string]*string)
	for source, d := range collectionDefaults {
		raw[source] = f.String("collect-"+source+"-interval", envDefault("AGEUI_COLLECT_"+strings.ToUpper(source)+"_INTERVAL", d.String()), "Polling interval for "+source)
	}
	return func() (collectorConfig, error) {
		c := collectorConfig{mode: *mode, intervals: make(map[string]time.Duration)}
		switch c.mode {
		case "passive", "active", "standby", "coordinated":
		default:
			return c, errors.New("invalid --collector-mode")
		}
		var err error
		c.extras, err = parseNodeExtraComplexes(*extras)
		if err != nil {
			return c, err
		}
		for key, value := range raw {
			interval, err := time.ParseDuration(*value)
			if err != nil || interval < 5*time.Second || interval > 24*time.Hour {
				return c, fmt.Errorf("--collect-%s-interval must be between 5s and 24h", key)
			}
			c.intervals[key] = interval
		}
		return c, nil
	}
}

type agentSnapshot struct {
	Source     string          `json:"source"`
	Agent      string          `json:"agent_id"`
	RunID      string          `json:"run_id"`
	Cluster    string          `json:"cluster"`
	Cell       string          `json:"cell"`
	Sequence   uint64          `json:"sequence"`
	Collected  time.Time       `json:"collected_at"`
	DurationMS int64           `json:"duration_ms"`
	Stale      bool            `json:"stale"`
	Data       json.RawMessage `json:"data,omitempty"`
}

type snapshotSource struct {
	interval time.Duration
	mu       sync.Mutex
	current  agentSnapshot
	running  chan struct{}
	next     time.Time
	due      time.Time
}

func (s *snapshotSource) read(now time.Time) agentSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.current
	result.Stale = result.Stale || result.Sequence == 0 || now.Sub(result.Collected) >= 2*s.interval
	return result
}

type agentCollector struct {
	run     string
	until   atomic.Pointer[time.Time]
	ctx     context.Context
	agent   *gridAgent
	sources map[string]*snapshotSource
	workers chan struct{}
	extras  []string
}

func newCollector(ctx context.Context, a *gridAgent, c collectorConfig) *agentCollector {
	if c.mode != "active" {
		return nil
	}
	collector := &agentCollector{run: a.runID, ctx: ctx, agent: a, sources: make(map[string]*snapshotSource), workers: make(chan struct{}, 2), extras: c.extras}
	for name, interval := range c.intervals {
		collector.sources[name] = &snapshotSource{interval: interval}
	}
	return collector
}

func (c *agentCollector) start() {
	// Discover configured complexes before the first qhost request.
	discovered, _ := c.trigger("resources")
	for name, s := range c.sources {
		go func() {
			if name == "nodes" {
				select {
				case <-discovered:
				case <-c.ctx.Done():
					return
				}
			}
			for c.active() {
				s.mu.Lock()
				due := s.due
				s.mu.Unlock()
				if delay := time.Until(due); delay > 0 {
					select {
					case <-c.ctx.Done():
						return
					case <-time.After(delay):
					}
					continue
				}
				done, ok := c.trigger(name)
				if ok {
					select {
					case <-c.ctx.Done():
						return
					case <-done:
					}
				}
			}
		}()
	}
}

// An accepted manual refresh belongs to the agent, not the HTTP connection.
// A source can have at most one queued or executing refresh.
func (c *agentCollector) trigger(name string) (<-chan struct{}, bool) {
	s := c.sources[name]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running != nil {
		return s.running, true
	}
	if time.Now().Before(s.next) || c.ctx.Err() != nil {
		return nil, false
	}
	done := make(chan struct{})
	s.running = done
	go c.refresh(name, s, done)
	return done, true
}

func (c *agentCollector) refresh(name string, s *snapshotSource, done chan struct{}) {
	defer close(done)
	select {
	case c.workers <- struct{}{}:
		defer func() { <-c.workers }()
	case <-c.ctx.Done():
		return
	}
	select {
	case c.agent.slots <- struct{}{}:
		defer func() { <-c.agent.slots }()
	case <-c.ctx.Done():
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, gridEngineTimeout)
	defer cancel()
	started := time.Now()
	if !c.active() {
		return
	}
	value, err := c.collect(ctx, name)
	var data []byte
	if err == nil {
		data, err = json.Marshal(value)
	}
	if err == nil {
		err = ctx.Err()
	}
	if !c.active() {
		return
	}
	if err == nil && len(data) > agentMaxOutput-1024 {
		err = errors.New("snapshot too large")
	}
	finished := time.Now()
	if err == nil && c.agent.buffer != nil {
		c.bufferMetrics(value, finished)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = nil
	s.due = finished.Add(s.interval)
	s.next = finished.Add(min(30*time.Second, s.interval/2))
	if err != nil {
		c.agent.recordFailure(name)
		s.current.Stale = true
		s.next = s.due
		slog.Warn("agent snapshot failed", "source", name, "duration", finished.Sub(started))
		return
	}
	a := c.agent
	s.current = agentSnapshot{
		Source: name, Agent: a.id, RunID: c.run, Cluster: a.cluster, Cell: a.cell,
		Sequence: s.current.Sequence + 1, Collected: finished.UTC(),
		DurationMS: finished.Sub(started).Milliseconds(), Data: data,
	}
	if a.metrics != nil {
		a.metrics.snapshots[name].Store(finished.Unix())
	}
}

func (a *gridAgent) serveSnapshot(w http.ResponseWriter, op string, in agentRequest) {
	c := a.currentCollector()
	if c == nil || (len(in.Args) != 1 && !(op == "snapshot" && len(in.Args) == 4)) || c.sources[in.Args[0]] == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	name := in.Args[0]
	if op == "refresh" {
		if _, ok := c.trigger(name); !ok {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	snapshot := c.sources[name].read(time.Now())
	if snapshot.Sequence == 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// Express the delay relative to the agent clock.
	delay := time.Until(snapshot.Collected.Add(c.sources[name].interval))
	w.Header().Set(snapshotPollHeader, (delay.Round(time.Second) + time.Second).String())
	if len(in.Args) == 4 && in.Args[1] == snapshot.Agent && in.Args[2] == snapshot.RunID && in.Args[3] == fmt.Sprint(snapshot.Sequence) {
		snapshot.Data = nil
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(snapshot)
}
