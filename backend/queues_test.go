package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
	queues, err := readGridEngineQueues(root, cell)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"compute.q", "default.q"}; !reflect.DeepEqual(queues, want) {
		t.Fatalf("queues = %v, want %v", queues, want)
	}
}
