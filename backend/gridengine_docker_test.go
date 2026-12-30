//go:build gridengine

package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// The Compose scenario captures both snapshots before waiting for accounting.
func TestGridEngineDocker(t *testing.T) {
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	expected := map[int]string{}
	for _, host := range []string{"execd-01", "execd-02"} {
		id, err := strconv.Atoi(strings.TrimSpace(string(read(host + ".id"))))
		if err != nil || id <= 0 || expected[id] != "" {
			t.Fatalf("invalid job ID for %s: %d", host, id)
		}
		expected[id] = host
	}
	for _, state := range []string{"held", "running"} {
		jobs, err := parseGridEngineJobs(read(state + ".xml"))
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int]bool{}
		for _, j := range jobs["tester"] {
			host := expected[j.ID]
			if host == "" || j.Status != state || j.Name != host {
				t.Fatalf("unexpected %s job: %+v", state, j)
			}
			if state == "running" && (j.Queue == nil || *j.Queue != "all.q" || j.Node == nil || *j.Node != host || j.Slots != 1) {
				t.Fatalf("wrong allocation for job %d on %s", j.ID, host)
			}
			seen[j.ID] = true
		}
		if len(seen) != len(expected) {
			t.Fatalf("%s jobs: %v, want %v", state, seen, expected)
		}
	}
	for _, line := range strings.Split(string(read("accounting")), "\n") {
		j, owner, ok := parseAccountingRecord(line)
		host := expected[int(j.ID)]
		if !ok || host == "" {
			continue
		}
		if owner != "tester" || j.Node != host || j.Name != host || j.Queue != "all.q" || j.Failed != 0 || j.ExitStatus != 0 || j.Ended <= j.Started {
			t.Fatalf("unexpected accounting for %s: %+v", owner, j)
		}
		delete(expected, int(j.ID))
	}
	if len(expected) != 0 {
		t.Fatalf("missing accounting: %v", expected)
	}
}
