package main

import (
	"strings"
	"time"

	"ageui/internal/gridengine"
)

// Capture only aggregates. The cluster feed must never include job IDs or owners.
type eventContext struct {
	QueueBefore *int     `json:"queue_slots_before,omitempty"`
	QueueAfter  *int     `json:"queue_slots_after,omitempty"`
	Jobs        *int     `json:"jobs,omitempty"`
	JobsAt      int64    `json:"jobs_at,omitempty"`
	Load        *float64 `json:"load,omitempty"`
	Processors  *int     `json:"processors,omitempty"`
	CPU         *float64 `json:"cpu_percent,omitempty"`
	RAM         *float64 `json:"ram_percent,omitempty"`
	Swap        *float64 `json:"swap_percent,omitempty"`
	Used        *int     `json:"used_slots,omitempty"`
	Total       *int     `json:"total_slots,omitempty"`
}

func eventHost(e clusterEvent) string {
	switch e.Kind {
	case "node_unreachable", "node_missing":
		return e.Object
	case "queue_changed":
		for _, flag := range "aAu" {
			if strings.ContainsRune(e.After, flag) && !strings.ContainsRune(e.Before, flag) {
				_, host, _ := strings.Cut(e.Object, "@")
				return host
			}
		}
	}
	return ""
}

func eventPercent(used, total string) *float64 {
	u, ok := parseQhostMemory(used)
	n, valid := parseQhostMemory(total)
	if !ok || !valid || n <= 0 {
		return nil
	}
	percent := u / n * 100
	return &percent
}

func (f *eventFeed) attachContext(events []clusterEvent, nodes []nodeStatus, at time.Time) {
	var hosts map[string]*eventContext
	for i, e := range events {
		host := eventHost(e)
		if host == "" {
			continue
		}
		if hosts == nil {
			hosts = make(map[string]*eventContext)
		}
		if hosts[host] == nil {
			hosts[host] = &eventContext{}
		}
		events[i].Context = hosts[host]
	}
	if len(hosts) == 0 {
		return
	}
	for _, node := range nodes {
		c := hosts[node.Name]
		if c == nil {
			continue
		}
		c.CPU, c.Processors = node.CPUPercent, node.Processors
		c.RAM = eventPercent(node.MemoryUsed, node.MemoryTotal)
		c.Swap = eventPercent(node.Complexes["swap_used"], node.Complexes["swap_total"])
		if load, ok := gridengine.ParseNodeLoad(node.Load); ok {
			c.Load = &load
		}
		if total, ok := configuredSlots(node.Queues); ok {
			c.Total = &total
		}
		used := 0
		for _, q := range node.Queues {
			if q.Used == nil {
				c.Used = nil
				break
			}
			used += *q.Used
			c.Used = &used
		}
	}
	if f.jobs == nil {
		return
	}
	// Successful refreshes replace the map. Count each job ID once per node,
	// including suspended jobs and grouping array elements like the queue view.
	f.jobs.mu.RLock()
	jobs, updated, stale := f.jobs.byOwner, f.jobs.updatedAt, f.jobs.stale
	f.jobs.mu.RUnlock()
	if stale || updated.IsZero() || updated.After(at) || at.Sub(updated) > 2*jobsRefreshInterval {
		return
	}
	ids := make(map[string]map[int]struct{})
	for _, list := range jobs {
		for _, j := range list {
			if j.Node == nil || hosts[*j.Node] == nil || (j.Status != "running" && j.Status != "suspended") {
				continue
			}
			if ids[*j.Node] == nil {
				ids[*j.Node] = make(map[int]struct{})
			}
			ids[*j.Node][j.ID] = struct{}{}
		}
	}
	for name, c := range hosts {
		count := len(ids[name])
		c.Jobs, c.JobsAt = &count, updated.Unix()
	}
}

// A changed instance alone cannot establish cluster-wide queue capacity.
// Include unchanged hosts and leave incomplete totals unknown.
func attachQueueTotals(events []clusterEvent, previous, current map[string]observedNode) {
	var before, after map[string]*int
	for i, e := range events {
		if e.Kind != "queue_slots_changed" {
			continue
		}
		if before == nil {
			before = queueSlotTotals(previous)
			after = queueSlotTotals(current)
		}
		name, _, _ := strings.Cut(e.Object, "@")
		events[i].Context = &eventContext{QueueBefore: before[name], QueueAfter: after[name]}
	}
}

func queueSlotTotals(nodes map[string]observedNode) map[string]*int {
	totals := make(map[string]*int)
	for _, node := range nodes {
		for _, q := range node.status.Queues {
			name, _, _ := strings.Cut(q.Name, "@")
			if node.misses != 0 || q.Total == nil {
				totals[name] = nil
				continue
			}
			total, seen := totals[name]
			if !seen {
				total = new(int)
				totals[name] = total
			}
			if total != nil {
				*total += *q.Total
			}
		}
	}
	return totals
}
