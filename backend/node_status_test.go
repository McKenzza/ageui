package main

import (
	"errors"
	"testing"
)

func TestParseNodeStatus(t *testing.T) {
	nodes, err := parseNodeStatus([]byte(`<?xml version="1.0"?>
<qhost>
  <host name="global"/>
  <host name="node1.example.com">
    <hostvalue name="arch_string">lx-amd64</hostvalue>
    <hostvalue name="num_proc">128</hostvalue>
    <hostvalue name="load_avg">12.4</hostvalue>
    <hostvalue name="mem_total">1024G</hostvalue>
    <hostvalue name="mem_used">508.3G</hostvalue>
    <resourcevalue name="m_mem_free" dominance="hc">515.747G</resourcevalue>
    <resourcevalue name="cpu" dominance="hl">31.25</resourcevalue>
    <resourcevalue name="gpu" dominance="hc">0</resourcevalue>
    <resourcevalue name="license_eda" dominance="gc">3/10</resourcevalue>
    <resourcevalue name="unconfigured" dominance="hf">enabled</resourcevalue>
    <resourcevalue name="unknown" dominance="hf">-NA-</resourcevalue>
    <queue name="compute.q">
      <queuevalue qname="compute.q" name="slots_used">8</queuevalue>
      <queuevalue qname="compute.q" name="slots_resv">0</queuevalue>
      <queuevalue qname="compute.q" name="slots">32</queuevalue>
      <queuevalue qname="compute.q" name="state_string">au</queuevalue>
    </queue>
  </host>
</qhost>`), []string{"gpu", "license_eda", "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("want one physical node, got %+v", nodes)
	}
	node := nodes[0]
	if node.Name != "node1.example.com" || node.Architecture != "lx-amd64" || node.Load != "12.4" ||
		node.MemoryUsed != "508.3G" || node.MemoryTotal != "1024G" || node.Processors == nil || *node.Processors != 128 {
		t.Fatalf("unexpected host fields: %+v", node)
	}
	if node.CPUPercent == nil || *node.CPUPercent != 31.25 {
		t.Fatalf("unexpected CPU utilization: %v", node.CPUPercent)
	}
	if node.MemoryFree == nil || *node.MemoryFree != (nodeResource{Value: "515.747G", Scope: "hc"}) {
		t.Fatalf("unexpected memory resource: %+v", node.MemoryFree)
	}
	if len(node.ExtraResources) != 2 || node.ExtraResources["gpu"] != (nodeResource{Value: "0", Scope: "hc"}) ||
		node.ExtraResources["license_eda"] != (nodeResource{Value: "3/10", Scope: "gc"}) {
		t.Fatalf("unexpected configured resources: %+v", node.ExtraResources)
	}
	if len(node.Queues) != 1 {
		t.Fatalf("unexpected queues: %+v", node.Queues)
	}
	queue := node.Queues[0]
	if queue.Name != "compute.q" || queue.State == nil || *queue.State != "au" ||
		queue.Used == nil || *queue.Used != 8 || queue.Reserved == nil || *queue.Reserved != 0 ||
		queue.Total == nil || *queue.Total != 32 {
		t.Fatalf("unexpected queue fields: %+v", queue)
	}
}

func TestNodeStatusKeepsLastSuccessfulSnapshot(t *testing.T) {
	var cache nodeStatusCache
	cache.record(nil, errors.New("qhost unavailable"))
	initial := cache.current([]string{"configured"})
	if initial.UpdatedAt != nil || len(initial.Nodes) != 1 || initial.Nodes[0].Name != "configured" {
		t.Fatalf("configured fallback not returned: %+v", initial)
	}
	cache.record([]nodeStatus{{Name: "online", Load: "0"}}, nil)
	fresh := cache.current(nil)
	cache.record(nil, errors.New("qhost unavailable"))
	stale := cache.current(nil)
	if fresh.UpdatedAt == nil || !stale.Stale || stale.UpdatedAt != fresh.UpdatedAt ||
		len(stale.Nodes) != 1 || stale.Nodes[0].Load != "0" {
		t.Fatalf("last successful metrics not retained: %+v", stale)
	}
}

func TestNodeLoadSources(t *testing.T) {
	nodes, err := parseNodeStatus([]byte(`<qhost>
  <host name="from-host">
    <hostvalue name="load_avg">0</hostvalue>
    <resourcevalue name="load_avg" dominance="hl">1.2</resourcevalue>
  </host>
  <host name="from-resource">
    <hostvalue name="load_avg">-</hostvalue>
    <resourcevalue name="load_avg" dominance="hl">2.3</resourcevalue>
    <resourcevalue name="load_medium" dominance="hl">4.5</resourcevalue>
  </host>
  <host name="from-medium">
    <resourcevalue name="load_avg" dominance="hl">-NA-</resourcevalue>
    <resourcevalue name="load_medium" dominance="hl">4.5</resourcevalue>
  </host>
  <host name="missing">
    <hostvalue name="load_avg">NaN</hostvalue>
    <resourcevalue name="load_medium" dominance="hl">-</resourcevalue>
  </host>
</qhost>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"from-host": "0", "from-resource": "2.3", "from-medium": "4.5", "missing": ""}
	if len(nodes) != len(want) {
		t.Fatalf("got %d nodes, want %d", len(nodes), len(want))
	}
	for _, node := range nodes {
		if node.Load != want[node.Name] {
			t.Errorf("%s load = %q, want %q", node.Name, node.Load, want[node.Name])
		}
	}
}
