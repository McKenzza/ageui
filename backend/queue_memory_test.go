package main

import "testing"

func TestSummarizeQueueMemory(t *testing.T) {
	nodes := []nodeStatus{
		{Name: "node1", MemoryUsed: "512M", MemoryTotal: "1G", Queues: []nodeQueue{{Name: "compute.q"}, {Name: "compute.q@node1"}, {Name: "shared.q"}}},
		{Name: "node2", MemoryUsed: "0", MemoryTotal: "2GiB", Queues: []nodeQueue{{Name: "compute.q"}}},
		{Name: "node3", MemoryUsed: "-", MemoryTotal: "2G", Queues: []nodeQueue{{Name: "compute.q"}}},
	}
	var cache nodeStatusCache
	cache.record(nodes, nil)
	memory, stale := cache.memoryForQueues()
	if stale || memory["compute.q"] != (queueMemory{UsedBytes: 512 << 20, TotalBytes: 3 << 30, ReportedHosts: 2, TotalHosts: 3}) {
		t.Fatalf("unexpected compute queue memory: %+v", memory["compute.q"])
	}
	rows := (&queueUsageCache{}).rows(nil, nil, memory, true)
	if len(rows) != 2 || rows[0].Memory == nil || !rows[0].Memory.Stale ||
		rows[1].Name != "shared.q" || rows[1].Memory == nil || rows[1].Memory.TotalBytes != 1<<30 {
		t.Fatalf("unexpected queue response: %+v", rows)
	}
}
