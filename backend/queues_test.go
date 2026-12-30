package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ageui/internal/gridengine"
)

func TestReadGridEngineQueues(t *testing.T) {
	root := t.TempDir()
	cell := "production"
	cellDir := filepath.Join(root, cell)
	spool := filepath.Join(root, "master-storage")
	for file, contents := range map[string]string{
		filepath.Join(cellDir, "common", "bootstrap"):   "# settings\nqmaster_spool_dir\t" + spool + "\n",
		filepath.Join(spool, "cqueues", "backend-name"): "qname\tcompute.q # cluster queue\nhostlist @nodes\n",
		filepath.Join(spool, "cqueues", "default.q"):    "# queue config\nqname default.q\n",
		filepath.Join(spool, "cqueues", ".temporary"):   "qname ignored.q\n",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	queues, err := gridengine.ReadQueues(root, cell)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"compute.q", "default.q"}; !reflect.DeepEqual(queues, want) {
		t.Fatalf("queues = %v, want %v", queues, want)
	}
}

func TestReadQueueHostMembership(t *testing.T) {
	root := t.TempDir()
	spool := filepath.Join(root, "default", "spool", "qmaster")
	for file, contents := range map[string]string{
		"cqueues/main":      "qname main.q\nhostlist node1 @top \\\n node3\n",
		"cqueues/empty":     "qname empty.q\nhostlist NONE\nseq_no 0\npriority -10\nh_stack 32M\nload_thresholds np_load_avg=1.75,[node2=1.5]\ncomplex_values slots=32\n",
		"cqueues/partial":   "qname partial.q\nhostlist node4 @missing @cycle\n",
		"cqueues/all":       "qname all.q\nhostlist @all\n",
		"hostgroups/@top":   "group_name @top\nhostlist node1, @nested\n",
		"hostgroups/@sub":   "group_name @nested\nhostlist node2 node3\n",
		"hostgroups/@cycle": "group_name @cycle\nhostlist @cycle\n",
		"exec_hosts/node1":  "hostname node1\n",
		"exec_hosts/global": "hostname global\n",
	} {
		path := filepath.Join(spool, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := gridengine.ReadQueueHostMembership(root, "default")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]queueHostMembership{
		"main.q": {Hosts: []string{"node1", "node2", "node3"}, Complete: true},
		"empty.q": {Hosts: []string{}, Complete: true, Parameters: map[string]string{
			"seq_no": "0", "priority": "-10", "h_stack": "32M", "load_thresholds": "np_load_avg=1.75,[node2=1.5]", "complex_values": "slots=32",
		}},
		"partial.q": {Hosts: []string{"node4"}},
		"all.q":     {Hosts: []string{"node1"}, Complete: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("queue host membership = %+v, want %+v", got, want)
	}
}
