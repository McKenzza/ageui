package main

import (
	"errors"
	"testing"
)

func TestSummarizeQueueResources(t *testing.T) {
	cpu1, cpu2 := 25.0, 75.0
	processors1, processors2 := 8, 24
	nodes := []nodeStatus{
		{Name: "node1", CPUPercent: &cpu1, Processors: &processors1, MemoryUsed: "512M", MemoryTotal: "1G", Queues: []nodeQueue{{Name: "compute.q"}, {Name: "compute.q@node1"}, {Name: "shared.q"}}},
		{Name: "node2", CPUPercent: &cpu2, Processors: &processors2, MemoryUsed: "0", MemoryTotal: "2GiB", Queues: []nodeQueue{{Name: "compute.q"}}},
		{Name: "node3", CPUPercent: &cpu2, MemoryUsed: "-", MemoryTotal: "2G", Queues: []nodeQueue{{Name: "compute.q"}}},
	}
	var cache nodeStatusCache
	cache.record(nodes, nil)
	resources, overall := cache.resourcesForQueues()
	compute := resources["compute.q"]
	if overall.Stale || compute.memory != (queueMemory{UsedBytes: 512 << 20, TotalBytes: 3 << 30, ReportedHosts: 2, TotalHosts: 3}) {
		t.Fatalf("unexpected compute queue memory: %+v", compute.memory)
	}
	if overall != compute.memory {
		t.Fatalf("shared node counted more than once in queue overview: %+v", overall)
	}
	if compute.cpu != (queueCPU{UsedProcessors: 20, TotalProcessors: 32, ReportedHosts: 2, TotalHosts: 3}) {
		t.Fatalf("unexpected compute queue CPU: %+v", compute.cpu)
	}
	cache.record(nil, errors.New("qhost unavailable"))
	resources, overall = cache.resourcesForQueues()
	rows := (&queueUsageCache{}).snapshot().rows(nil, nil, resources, overall.Stale)
	if len(rows) != 2 || rows[0].Memory == nil || !rows[0].Memory.Stale ||
		rows[0].CPU == nil || !rows[0].CPU.Stale || rows[0].CPU.UsedProcessors != 20 ||
		rows[1].Name != "shared.q" || rows[1].Memory == nil || rows[1].Memory.TotalBytes != 1<<30 {
		t.Fatalf("unexpected queue response: %+v", rows)
	}
}
