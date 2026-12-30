package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"ageui/internal/gridengine"
)

const snapshotHeader = "AgeUI-Snapshot-Version"
const snapshotPollHeader = "AgeUI-Snapshot-Poll"

// Each worker owns a cursor. Never retain the serialized payload between polls.
type snapshotCursor struct {
	agentSnapshot
	delay time.Duration
}

func (s *snapshotCursor) read(ctx context.Context, c *agentClient, source string, dst any) (bool, error) {
	args := []string{source}
	if s.Sequence != 0 && s.Source == source && s.Cluster == c.cluster && s.Cell == c.cell {
		args = append(args, s.Agent, s.RunID, fmt.Sprint(s.Sequence))
	}
	var h http.Header
	raw, err := c.request(ctx, "snapshot", agentRequest{Args: args}, agentMaxOutput, &h)
	if err != nil {
		return false, err
	}
	var next agentSnapshot
	if h.Get(snapshotHeader) != "1" || json.Unmarshal(raw, &next) != nil || next.Cluster != c.cluster || next.Cell != c.cell || next.Source != source || next.Agent == "" || next.RunID == "" || next.Collected.IsZero() || next.Sequence == 0 {
		return false, errors.New("invalid agent snapshot")
	}
	s.delay, _ = time.ParseDuration(h.Get(snapshotPollHeader))
	if len(args) == 4 && next.Agent == s.Agent && next.RunID == s.RunID {
		if next.Sequence < s.Sequence || next.Sequence == s.Sequence && !next.Collected.Equal(s.Collected) {
			return false, errors.New("inconsistent agent sequence")
		}
		if next.Sequence == s.Sequence {
			s.Stale = next.Stale
			return false, nil
		}
	}
	if len(next.Data) == 0 || next.Data[0] != '{' || json.Unmarshal(next.Data, dst) != nil {
		return false, errors.New("invalid snapshot data")
	}
	switch data := dst.(type) {
	case *collectedJobs:
		if data.ByOwner == nil || data.Queues == nil {
			return false, errors.New("missing jobs")
		}
	case *collectedNodes:
		if data.Nodes == nil {
			return false, errors.New("missing nodes")
		}
	case *collectedUsage:
		if data.Queues == nil {
			return false, errors.New("missing queue usage")
		}
	}
	next.Data = nil
	s.agentSnapshot = next
	return true, nil
}

func (s *snapshotCursor) pollError(err error) error {
	if err == nil && s.Stale {
		return errors.New("stale agent snapshot")
	}
	return err
}

func pollSnapshots(ctx context.Context, source string, poll func() error, cursors ...*snapshotCursor) {
	failed := false
	for ctx.Err() == nil {
		err := poll()
		if err != nil && !failed && ctx.Err() == nil {
			slog.WarnContext(ctx, "agent_snapshot_unavailable", "source", source, "error", err)
		}
		failed = err != nil
		delay := 30 * time.Second
		for _, s := range cursors {
			delay = min(delay, s.delay)
		}
		if failed || delay < 5*time.Second {
			delay = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (g *gridEngine) preparedJobs(ctx context.Context, s *snapshotCursor) (collectedJobs, error) {
	var data collectedJobs
	_, err := s.read(ctx, g.remote, "jobs", &data)
	if !g.adminJobActions {
		for _, list := range data.ByOwner {
			for i := range list {
				list[i].ExecutionAction = ""
				list[i].OperatorHold = nil
			}
		}
	}
	return data, err
}

func (g *gridEngine) initialJobs(ctx context.Context, s *snapshotCursor) (collectedJobs, error) {
	for {
		data, err := g.preparedJobs(ctx, s)
		if err == nil {
			return data, nil
		}
		select {
		case <-ctx.Done():
			return collectedJobs{}, err
		case <-time.After(500 * time.Millisecond):
			if g.remote.pool != nil && !g.remote.pool.current.Load().prepared {
				jobs, err := g.jobs(ctx)
				return collectedJobs{ByOwner: jobs}, err
			}
		}
	}
}

func (cache *jobCache) watchPrepared(ctx context.Context, g *gridEngine) {
	cache.mu.Lock()
	s := cache.cursor
	cache.cursor = snapshotCursor{}
	cache.mu.Unlock()
	pollSnapshots(ctx, "jobs", func() error {
		data, err := g.preparedJobs(ctx, &s)
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A manual read or mutation can overtake a periodic poll.
		if err != nil {
			cache.stale = true
			return err
		}
		if s.Collected.Before(cache.updatedAt) || s.Collected.Add(-time.Duration(s.DurationMS)*time.Millisecond).Before(cache.changedAt) {
			return nil
		}
		if data.ByOwner != nil {
			cache.byOwner, cache.byQueue, cache.activeCount, cache.updatedAt = data.ByOwner, data.Queues, data.Active, s.Collected
		}
		cache.stale = s.Stale
		return nil
	}, &s)
}

func watchPreparedRoles(ctx context.Context, c *agentClient, dst *atomic.Pointer[gridRoles]) {
	var s snapshotCursor
	pollSnapshots(ctx, "roles", func() error {
		previous := dst.Load()
		var lists map[string][]string
		changed, err := s.read(ctx, c, "roles", &lists)
		if err != nil || s.Stale {
			dst.CompareAndSwap(previous, &gridRoles{})
			s = snapshotCursor{}
			return err
		}
		if changed {
			names := func(key string) map[string]bool {
				list, ok := lists[key]
				if !ok {
					return nil
				}
				set := make(map[string]bool, len(list))
				for _, name := range list {
					set[name] = true
				}
				return set
			}
			dst.CompareAndSwap(previous, &gridRoles{managers: names("managers"), operators: names("operators")})
		}
		return nil
	}, &s)
}

func (a *application) watchUsage(ctx context.Context, c *agentClient, collect func(context.Context, time.Time, map[string]queueSlots)) {
	var s snapshotCursor
	pollSnapshots(ctx, "usage", func() error {
		var data collectedUsage
		changed, err := s.read(ctx, c, "usage", &data)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cache := &a.queueUsage
		cache.mu.Lock()
		wasStale := cache.stale
		cache.stale = err != nil || s.Stale
		if changed {
			at := s.Collected
			cache.slots, cache.updatedAt = data.Queues, &at
		}
		cache.mu.Unlock()
		if changed || wasStale != (err != nil || s.Stale) {
			a.events.observe(ctx, time.Now(), "qstat -g c", nil, s.pollError(err))
		}
		if changed && collect != nil {
			collect(ctx, s.Collected, data.Queues)
		}
		return err
	}, &s)
}

func (a *application) watchNodes(ctx context.Context, c *agentClient, extras []string, collect func(context.Context, time.Time, []nodeStatus)) {
	var s snapshotCursor
	pollSnapshots(ctx, "nodes", func() error {
		var data collectedNodes
		changed, err := s.read(ctx, c, "nodes", &data)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cache := &a.nodeStatus
		wasStale := cache.current(nil).Stale
		if changed {
			for i := range data.Nodes {
				n := &data.Nodes[i]
				n.Topology = data.Topology[n.Name]
				for key := range n.ExtraResources {
					if !slices.Contains(extras, key) {
						delete(n.ExtraResources, key)
					}
				}
			}
			cache.recordAt(data.Nodes, nil, s.Collected, s.Stale)
		} else {
			cache.mu.Lock()
			cache.snapshot.Stale = err != nil || s.Stale
			cache.mu.Unlock()
		}
		if changed || wasStale != (err != nil || s.Stale) {
			a.events.observe(ctx, time.Now(), "qhost", cache.current(nil).Nodes, s.pollError(err))
		}
		if changed && collect != nil {
			collect(ctx, s.Collected, data.Nodes)
		}
		return err
	}, &s)
}

func (a *application) watchHosts(ctx context.Context, c *agentClient) {
	var q, h snapshotCursor
	var queues map[string][]queueSetting
	var groups map[string][]string
	var nodesAt *time.Time
	pollSnapshots(ctx, "hosts", func() error {
		var nextQ map[string][]queueSetting
		var nextH map[string][]string
		qc, qe := q.read(ctx, c, "queues", &nextQ)
		hc, he := h.read(ctx, c, "groups", &nextH)
		if qc {
			queues = nextQ
		}
		if hc {
			groups = nextH
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := errors.Join(qe, he)
		nodes := a.nodeStatus.current(a.nodes)
		cache := &a.queueHosts
		cache.mu.Lock()
		defer cache.mu.Unlock()
		stale := err != nil || q.Stale || h.Stale || q.RunID != h.RunID || q.Agent != h.Agent
		if stale != cache.stale {
			cache.stale = stale
			cache.revision++
		}
		if queues != nil && groups != nil && q.RunID == h.RunID && q.Agent == h.Agent && (qc || hc || nodesAt != nodes.UpdatedAt) {
			var names []string
			if nodes.UpdatedAt != nil || len(nodes.Nodes) > 0 {
				names = make([]string, len(nodes.Nodes))
			}
			for i, n := range nodes.Nodes {
				names[i] = n.Name
			}
			cache.membership = gridengine.QueueMembership(queues, groups, names)
			nodesAt = nodes.UpdatedAt
			cache.revision++
		}
		return err
	}, &q, &h)
}
