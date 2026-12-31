//go:build gridengine

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Only the isolated Compose profile supplies the client certificate and job IDs.
func TestGridEngineDocker(t *testing.T) {
	ctx := t.Context()
	cfg := backendConfig{sgeCell: "default", agent: agentConfig{mode: "remote", url: "https://127.0.0.1:9443", ca: "ca.pem", cert: "client.pem", key: "client.key"}}
	cfg.api.gridMax = 2
	cfg.metrics.clusterID = "default"
	engine, err := configuredEngine(ctx, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	var health agentHealth
	if err := engine.remote.get(ctx, "health", &health); err != nil {
		t.Fatal(err)
	}
	if !health.Ready || !health.Alive || !health.Qmaster || health.ClientVersion == "" || health.Protocol != "1" || health.ID != "qmaster" || health.RunID == "" {
		t.Fatalf("unexpected agent health: %+v", health)
	}
	t.Logf("agent ready with %s", health.ClientVersion)
	checkCollectorStartup(t, engine.remote, health)
	if !engine.prepared {
		t.Fatal("active agent did not negotiate snapshots")
	}
	var cursor snapshotCursor
	prepared, err := engine.preparedJobs(ctx, &cursor)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := engine.jobs(ctx)
	if err != nil || !reflect.DeepEqual(prepared.ByOwner, direct) {
		t.Fatalf("prepared jobs differ from direct jobs: %v", err)
	}
	if changed, err := cursor.read(ctx, engine.remote, "jobs", &collectedJobs{}); changed || err != nil {
		t.Fatalf("unchanged jobs: %v %v", changed, err)
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	local, err := newGridEngine(ctx, os.Getenv("SGE_ROOT"), "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	// Both jobs are still held, so allocations and queue slots are stable.
	// Load and memory can change between the two qhost invocations.
	allocations := func(g *gridEngine) map[string][]nodeQueue {
		t.Helper()
		nodes, err := g.drainNodes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		queues := make(map[string][]nodeQueue)
		for _, n := range nodes {
			queues[n.Name] = n.Queues
		}
		return queues
	}
	if a, b := allocations(local), allocations(engine); len(a) < 2 || !reflect.DeepEqual(a, b) {
		t.Fatalf("qhost queues differ: local=%+v remote=%+v", a, b)
	}
	slots, err := local.queueUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	otherSlots, err := engine.queueUsage(ctx)
	if err != nil || slots["all.q"].Total != 2 || !reflect.DeepEqual(slots, otherSlots) {
		t.Fatalf("queue slots: local=%+v remote=%+v err=%v", slots, otherSlots, err)
	}
	expected := map[int]string{}
	for _, host := range []string{"execd-01", "execd-02"} {
		id, err := strconv.Atoi(strings.TrimSpace(string(read("/tmp/" + host + ".id"))))
		if err != nil || id <= 0 || expected[id] != "" {
			t.Fatalf("invalid job ID for %s: %d", host, id)
		}
		expected[id] = host
	}
	for _, state := range []string{"held", "running"} {
		jobs, err := engine.jobs(ctx)
		if state == "running" {
			for deadline := time.Now().Add(45 * time.Second); err == nil && time.Now().Before(deadline); {
				list := jobs["tester"]
				if len(list) == 2 && list[0].Status == state && list[1].Status == state {
					break
				}
				time.Sleep(time.Second)
				jobs, err = engine.jobs(ctx)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		other, err := local.jobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(jobs, other) {
			t.Fatalf("%s snapshots differ: remote=%+v local=%+v", state, jobs, other)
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
		t.Logf("%s jobs: %v", state, expected)
		if state == "held" {
			for id := range expected {
				rows, _ := selectedJobs(jobs["tester"], id, "")
				writeCtx, err := engine.prepareJobWrite(ctx, "tester", "", rows, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := engine.changeJob(writeCtx, "resume", id, ""); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); {
		file, err := engine.remote.open(ctx, "accounting")
		if err == nil {
			info, _ := file.Stat()
			if info.Size() > 1<<20 {
				t.Fatal("unexpected accounting size")
			}
			data := make([]byte, info.Size())
			_, err = file.ReadAt(data, 0)
			file.Close()
			if err != nil && err != io.EOF {
				t.Fatal(err)
			}
			if strings.Count(string(data), "all.q:") >= 2 {
				checkAccounting(t, expected, string(data))
				checkAgentMetrics(t)
				return
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatal("timed out waiting for accounting")
}

func checkAccounting(t *testing.T, expected map[int]string, data string) {
	for _, line := range strings.Split(data, "\n") {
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

func checkAgentMetrics(t *testing.T) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://127.0.0.1:9093/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("agent metrics status=%d err=%v", res.StatusCode, err)
	}
	const labels = `agent="qmaster",cell="default",cluster="default"`
	for _, sample := range []string{"ageui_ready 1", "ageui_agent_qmaster_up{" + labels + "} 1", "ageui_agent_command_errors_total{" + labels + `,operation="jobs"} 0`} {
		if !strings.Contains(string(data), "\n"+sample+"\n") {
			for line := range strings.Lines(string(data)) {
				if strings.HasPrefix(line, "ageui_ready") || strings.HasPrefix(line, "ageui_agent_last_success_timestamp_seconds") {
					t.Log(strings.TrimSpace(line))
				}
			}
			t.Errorf("missing %s", sample)
		}
	}
}

func checkCollectorStartup(t *testing.T, c *agentClient, health agentHealth) {
	t.Helper()
	if health.Mode != "active" || len(health.Intervals) != len(collectionDefaults) {
		t.Fatalf("missing collector settings: %+v", health)
	}
	deadline := time.Now().Add(12 * time.Second)
	for _, name := range []string{"jobs", "usage", "nodes", "resources", "roles", "queues", "groups"} {
		var snapshot agentSnapshot
		for {
			raw, err := c.call(t.Context(), "snapshot", agentRequest{Args: []string{name}}, agentMaxOutput)
			if err == nil {
				if err = json.Unmarshal(raw, &snapshot); err != nil {
					t.Fatal(err)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("cold start %s: %v", name, err)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if snapshot.Sequence == 0 {
			continue
		}
		if snapshot.Source != name || snapshot.RunID != health.RunID || snapshot.Sequence != 1 || snapshot.Stale {
			t.Fatalf("invalid initial snapshot for %s", name)
		}
		t.Logf("cold start %s: %d ms", name, snapshot.DurationMS)
		if name == "jobs" {
			var jobs collectedJobs
			if err := json.Unmarshal(snapshot.Data, &jobs); err != nil || len(jobs.ByOwner["tester"]) != 2 {
				t.Fatal("missing held jobs", err)
			}
		}
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://127.0.0.1:9093/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "ageui_agent_command_duration_seconds_count") || strings.HasPrefix(line, "ageui_ready") {
			t.Log(strings.TrimSpace(line))
		}
	}
}
