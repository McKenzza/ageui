package main

import (
	"context"
	"time"

	"ageui/internal/gridengine"
)

type queueMetric struct {
	queueSlots
	Jobs   *queueJobStats `json:"jobs,omitempty"`
	Memory *queueMemory   `json:"memory,omitempty"`
	CPU    *queueCPU      `json:"cpu,omitempty"`
}

type nodeMetric struct {
	SwapUsedBytes    *float64    `json:"swap_used_bytes,omitempty"`
	SwapTotalBytes   *float64    `json:"swap_total_bytes,omitempty"`
	Processors       *int        `json:"processors,omitempty"`
	Load             *float64    `json:"load,omitempty"`
	CPUPercent       *float64    `json:"cpu_percent,omitempty"`
	MemoryUsedBytes  *float64    `json:"memory_used_bytes,omitempty"`
	MemoryTotalBytes *float64    `json:"memory_total_bytes,omitempty"`
	MemoryFreeBytes  *float64    `json:"m_mem_free_bytes,omitempty"`
	Queues           []nodeQueue `json:"queues"`
}

func (a *application) collectQueueMetrics(ctx context.Context, at time.Time, slots map[string]queueSlots) {
	jobs := a.jobs.queueStats()
	resources, total := a.nodeStatus.resourcesForQueues()
	collectMetrics(ctx, a.metrics, queueMetricKind, at, queueRows(slots, jobs, resources, total))
}

func queueRows(slots map[string]queueSlots, jobs map[string]queueJobStats, resources map[string]queueResources, total queueMemory) []metricRow[queueMetric] {
	rows := make([]metricRow[queueMetric], 0, len(slots))
	for name, counts := range slots {
		data := queueMetric{queueSlots: counts}
		if jobs != nil {
			stats := jobs[name]
			data.Jobs = &stats
		}
		if stats, exists := resources[name]; exists && !total.Stale {
			if stats.memory.ReportedHosts > 0 {
				data.Memory = &stats.memory
			}
			if stats.cpu.ReportedHosts > 0 {
				data.CPU = &stats.cpu
			}
		}
		rows = append(rows, metricRow[queueMetric]{name: name, data: data})
	}
	return rows
}

func (a *application) collectNodeMetrics(ctx context.Context, at time.Time, nodes []nodeStatus) {
	collectMetrics(ctx, a.metrics, nodeMetricKind, at, nodeRows(nodes))
}
func nodeRows(nodes []nodeStatus) []metricRow[nodeMetric] {
	rows := make([]metricRow[nodeMetric], 0, len(nodes))
	for _, node := range nodes {
		data := nodeMetric{SwapUsedBytes: metricMemory(node.Complexes["swap_used"]), SwapTotalBytes: metricMemory(node.Complexes["swap_total"]),
			Processors: node.Processors, CPUPercent: node.CPUPercent, Queues: node.Queues,
			MemoryUsedBytes: metricMemory(node.MemoryUsed), MemoryTotalBytes: metricMemory(node.MemoryTotal)}
		if node.MemoryFree != nil {
			data.MemoryFreeBytes = metricMemory(node.MemoryFree.Value)
		}
		if load, ok := gridengine.ParseNodeLoad(node.Load); ok {
			data.Load = &load
		}
		rows = append(rows, metricRow[nodeMetric]{name: node.Name, data: data})
	}
	return rows
}

func metricMemory(value string) *float64 {
	if bytes, ok := parseQhostMemory(value); ok {
		return &bytes
	}
	return nil
}

func collectMetrics[T any](ctx context.Context, store *metricsStore, kind string, at time.Time, rows []metricRow[T]) {
	writeCtx, cancel := context.WithTimeout(ctx, metricsTimeout)
	defer cancel()
	if err := writeMetrics(writeCtx, store, kind, at, rows); err != nil && ctx.Err() == nil {
		logMetricsFailure(ctx, store.cfg.driver, "write_"+kind, err)
	}
}
