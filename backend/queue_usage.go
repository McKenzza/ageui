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
}

type queueUsageRow struct {
	Name   string         `json:"name"`
	Slots  *queueSlots    `json:"slots"`
	Jobs   *queueJobStats `json:"jobs"`
	Memory *queueMemory   `json:"memory,omitempty"`
	CPU    *queueCPU      `json:"cpu,omitempty"`
}

type queueJobStats struct {
	Count        int      `json:"count"`
	AverageSlots *float64 `json:"average_slots"`
}

func summarizeQueueJobs(byOwner map[string][]job) map[string]queueJobStats {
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
			stats.slots += job.Slots
		}
	}
	result := make(map[string]queueJobStats, len(queues))
	for name, stats := range queues {
		count := len(stats.ids)
		average := float64(stats.slots) / float64(count)
		result[name] = queueJobStats{Count: count, AverageSlots: &average}
	}
	return result
}

type queueUsageCache struct {
	mu    sync.RWMutex
	slots map[string]queueSlots
}

func (g *gridEngine) queueUsage(ctx context.Context) (map[string]queueSlots, error) {
	query := exec.CommandContext(ctx, g.qstat, "-g", "c")
	query.Env = append(slices.Clone(g.env), "LC_ALL=C")
	output, err := query.Output()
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
		if available > 0 && available < len(fields) {
			if free, err := strconv.Atoi(fields[available]); err == nil && free >= 0 {
				slots.Available = &free
			}
		}
		result[fields[0]] = slots
	}
	return result, nil
}

func (cache *queueUsageCache) refresh(ctx context.Context, engine *gridEngine) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		started := time.Now()
		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		slots, err := engine.queueUsage(queryCtx)
		timedOut := queryCtx.Err() == context.DeadlineExceeded
		cancel()
		cache.mu.Lock()
		cache.slots = slots
		cache.mu.Unlock()
		duration := float64(time.Since(started)) / float64(time.Millisecond)
		if err == nil {
			slog.DebugContext(ctx, "grid_engine_queue_usage_refreshed", "duration_ms", duration, "queue_count", len(slots))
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

func (cache *queueUsageCache) rows(configured []string, jobs map[string]queueJobStats, resources map[string]queueResources, stale bool) []queueUsageRow {
	cache.mu.RLock()
	slots := cache.slots
	cache.mu.RUnlock()

	names := make(map[string]*queueSlots, len(configured)+len(slots))
	for _, name := range configured {
		names[name] = nil
	}
	for name, counts := range slots {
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
