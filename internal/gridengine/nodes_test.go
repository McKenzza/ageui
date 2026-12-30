package gridengine

import (
	"encoding/json"
	"testing"
)

func TestNodeAllocationVisibility(t *testing.T) {
	nodes, err := ParseNodeStatus([]byte(`<qhost><host name="exec.example.org"><job/>
 <resourcevalue name="m_topology">SCC</resourcevalue>
 <queue name="main.q"><job/><queuevalue name="slots_used">1</queuevalue></queue></host></qhost>`), nil)
	if err != nil || len(nodes) != 1 || len(nodes[0].Queues) != 1 {
		t.Fatalf("nodes=%+v err=%v", nodes, err)
	}
	n := nodes[0]
	if n.JobCount != 2 || n.Queues[0].JobCount != 1 || !n.Queues[0].HasJobs || n.Topology.CPU != "SCC" {
		t.Fatalf("allocation=%+v", n)
	}
	data, err := json.Marshal(n)
	if err != nil || string(data) != `{"name":"exec.example.org","queues":[{"name":"main.q","state":null,"used_slots":1}]}` {
		t.Fatalf("public snapshot=%s err=%v", data, err)
	}
}

func TestNodeResourceFallback(t *testing.T) {
	names := NodeQueryResources("cpu cpu DOUBLE\ngpu gpu INT\ngpu gpu INT\n", []string{"gpu", "unknown"})
	if len(names) != 2 || names[0] != "cpu" || names[1] != "gpu" {
		t.Fatal(names)
	}
	if nodes, err := ParseNodeStatus([]byte("<qhost>"), nil); err == nil || nodes != nil {
		t.Fatal("accepted incomplete qhost report")
	}
}
