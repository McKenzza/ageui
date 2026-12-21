package main

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const queueUsageInterval = time.Minute

type queueSlots struct {
	Used      int  `json:"used_slots"`
	Total     int  `json:"total_slots"`
	Available *int `json:"available_slots,omitempty"`
	Reserved  *int `json:"reserved_slots,omitempty"`
}

type queueUsageRow struct {
	Name      string         `json:"name"`
	Slots     *queueSlots    `json:"slots"`
	Jobs      *queueJobStats `json:"jobs"`
	Memory    *queueMemory   `json:"memory,omitempty"`
	CPU       *queueCPU      `json:"cpu,omitempty"`
	UpdatedAt *time.Time     `json:"updated_at,omitempty"`
	Stale     bool           `json:"stale,omitempty"`
}

type queueJobStats struct {
	Count        int      `json:"count"`
	AverageSlots *float64 `json:"average_slots"`
}

func summarizeQueueJobs(byOwner map[string][]job) (map[string]queueJobStats, int) {
	active := make(map[int]struct{})
	type allocation struct {
		ids   map[int]struct{}
		slots int
	}
	queues := make(map[string]*allocation)
	for _, jobs := range byOwner {
		for _, job := range jobs {
			if job.Queue == nil || job.Slots <= 0 || (job.Status != "running" && job.Status != "suspended") {
				continue
			}
			name := *job.Queue
			stats := queues[name]
			if stats == nil {
				stats = &allocation{ids: make(map[int]struct{})}
				queues[name] = stats
			}
			stats.ids[job.ID] = struct{}{}
			active[job.ID] = struct{}{}
			stats.slots += job.Slots
		}
	}
	result := make(map[string]queueJobStats, len(queues))
	for name, stats := range queues {
		count := len(stats.ids)
		average := float64(stats.slots) / float64(count)
		result[name] = queueJobStats{Count: count, AverageSlots: &average}
	}
	return result, len(active)
}

type queueUsageCache struct {
	mu        sync.RWMutex
	slots     map[string]queueSlots
	updatedAt *time.Time
	stale     bool
}

func (g *gridEngine) queueUsage(ctx context.Context) (map[string]queueSlots, error) {
	query := exec.CommandContext(ctx, g.qstat, "-g", "c")
	query.Env = append(slices.Clone(g.env), "LC_ALL=C")
	output, err := g.output(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("run Grid Engine qstat -g c: %w", err)
	}
	return parseQueueUsage(string(output))
}

func parseQueueUsage(output string) (map[string]queueSlots, error) {
	result := make(map[string]queueSlots)
	output = strings.TrimSpace(output)
	if output == "" {
		return result, nil
	}
	header, rows, _ := strings.Cut(output, "\n")
	columns := strings.Fields(header)
	if len(columns) < 2 || columns[0] != "CLUSTER" || columns[1] != "QUEUE" {
		return nil, fmt.Errorf("unexpected qstat cluster queue header")
	}
	// The first two header words describe a single field in each row.
	used := slices.Index(columns[2:], "USED") + 1
	total := slices.Index(columns[2:], "TOTAL") + 1
	available := slices.Index(columns[2:], "AVAIL") + 1
	reserved := slices.Index(columns[2:], "RES") + 1
	if used == 0 || total == 0 {
		return nil, fmt.Errorf("qstat cluster queue header is missing slot columns")
	}
	for _, line := range strings.Split(rows, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Trim(line, "- \t") == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) <= max(used, total) {
			return nil, fmt.Errorf("incomplete qstat cluster queue row")
		}
		busy, busyErr := strconv.Atoi(fields[used])
		capacity, capacityErr := strconv.Atoi(fields[total])
		if busyErr != nil || capacityErr != nil || busy < 0 || capacity < 0 {
			return nil, fmt.Errorf("invalid qstat cluster queue slot counts")
		}
		slots := queueSlots{Used: busy, Total: capacity}
		slots.Available = optionalQueueCount(fields, available)
		slots.Reserved = optionalQueueCount(fields, reserved)
		result[fields[0]] = slots
	}
	return result, nil
}

func optionalQueueCount(fields []string, column int) *int {
	if column <= 0 || column >= len(fields) {
		return nil
	}
	return nonnegativeInt(fields[column])
}

func (cache *queueUsageCache) record(slots map[string]queueSlots, err error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.stale = err != nil
	if err == nil {
		now := time.Now().UTC()
		cache.slots, cache.updatedAt = slots, &now
	}
}

func (cache *queueUsageCache) refresh(ctx context.Context, engine *gridEngine, collect func(context.Context, time.Time, map[string]queueSlots), events *eventFeed) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		started := time.Now()
		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		slots, err := engine.queueUsage(queryCtx)
		timedOut := queryCtx.Err() == context.DeadlineExceeded
		cancel()
		cache.record(slots, err)
		if ctx.Err() == nil {
			events.observe(ctx, time.Now(), "qstat -g c", nil, err)
		}
		duration := float64(time.Since(started)) / float64(time.Millisecond)
		if err == nil {
			slog.DebugContext(ctx, "grid_engine_queue_usage_refreshed", "duration_ms", duration, "queue_count", len(slots))
			if collect != nil {
				collect(ctx, started, slots)
			}
		} else if ctx.Err() == nil {
			slog.WarnContext(ctx, "grid_engine_queue_usage_failed", "error", err, "timeout", timedOut, "duration_ms", duration)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type queueSlotSnapshot struct {
	slots     map[string]queueSlots
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Stale     bool       `json:"stale"`
}

func (cache *queueUsageCache) snapshot() queueSlotSnapshot {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	return queueSlotSnapshot{slots: cache.slots, UpdatedAt: cache.updatedAt, Stale: cache.stale}
}

func (snapshot queueSlotSnapshot) rows(configured []string, jobs map[string]queueJobStats, resources map[string]queueResources, stale bool) []queueUsageRow {
	names := make(map[string]*queueSlots, len(configured)+len(snapshot.slots))
	for _, name := range configured {
		names[name] = nil
	}
	for name, counts := range snapshot.slots {
		names[name] = &counts
	}
	for name := range jobs {
		if _, exists := names[name]; !exists {
			names[name] = nil
		}
	}
	for name := range resources {
		if _, exists := names[name]; !exists {
			names[name] = nil
		}
	}
	rows := make([]queueUsageRow, 0, len(names))
	for name, counts := range names {
		row := queueUsageRow{Name: name, Slots: counts}
		if counts != nil {
			row.UpdatedAt, row.Stale = snapshot.UpdatedAt, snapshot.Stale
		}
		if jobs != nil {
			stats := jobs[name]
			row.Jobs = &stats
		}
		if stats, exists := resources[name]; exists {
			stats.memory.Stale, stats.cpu.Stale = stale, stale
			row.Memory, row.CPU = &stats.memory, &stats.cpu
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}
