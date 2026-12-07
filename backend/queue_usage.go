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
	Used  int `json:"used_slots"`
	Total int `json:"total_slots"`
}

type queueUsageRow struct {
	Name  string      `json:"name"`
	Slots *queueSlots `json:"slots"`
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
		result[fields[0]] = queueSlots{Used: busy, Total: capacity}
	}
	return result, nil
}

func (cache *queueUsageCache) refresh(ctx context.Context, engine *gridEngine) {
	ticker := time.NewTicker(queueUsageInterval)
	defer ticker.Stop()
	for {
		queryCtx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
		slots, err := engine.queueUsage(queryCtx)
		cancel()
		cache.mu.Lock()
		cache.slots = slots
		cache.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			slog.Warn("grid_engine_queue_usage_failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (cache *queueUsageCache) rows(configured []string) []queueUsageRow {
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
	rows := make([]queueUsageRow, 0, len(names))
	for name, counts := range names {
		rows = append(rows, queueUsageRow{Name: name, Slots: counts})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}
