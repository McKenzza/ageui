package main

import (
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentCollectorConfig(t *testing.T) {
	for _, key := range []string{"AGEUI_COLLECTOR_MODE", "AGEUI_NODE_EXTRA_COMPLEXES"} {
		t.Setenv(key, "")
	}
	for name := range collectionDefaults {
		t.Setenv("AGEUI_COLLECT_"+strings.ToUpper(name)+"_INTERVAL", "")
	}
	parse := func(args ...string) (collectorConfig, error) {
		f := flag.NewFlagSet("agent", flag.ContinueOnError)
		resolve := registerCollectors(f)
		if err := f.Parse(args); err != nil {
			return collectorConfig{}, err
		}
		return resolve()
	}
	cfg, err := parse()
	if err != nil || cfg.mode != "passive" || cfg.intervals["jobs"] != 30*time.Second || cfg.intervals["nodes"] != time.Minute || cfg.intervals["queues"] != 5*time.Minute {
		t.Fatal(cfg, err)
	}
	for _, arg := range []string{"--collector-mode=auto", "--collect-jobs-interval=0", "--collect-groups-interval=4s", "--collect-nodes-interval=25h", "--node-extra-complexes=-bad"} {
		if _, err := parse(arg); err == nil {
			t.Errorf("accepted %s", arg)
		}
	}
	t.Setenv("AGEUI_COLLECTOR_MODE", "standby")
	t.Setenv("AGEUI_COLLECT_JOBS_INTERVAL", "7s")
	cfg, err = parse()
	if err != nil || cfg.mode != "standby" || cfg.intervals["jobs"] != 7*time.Second {
		t.Fatal(cfg, err)
	}
	cfg, err = parse("--collector-mode=active", "--collect-jobs-interval=6s", "--node-extra-complexes=gpu")
	if err != nil || cfg.mode != "active" || cfg.intervals["jobs"] != 6*time.Second || len(cfg.extras) != 1 {
		t.Fatal(cfg, err)
	}
}

func collectorRequest(a *gridAgent, op, source string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/"+op, strings.NewReader(fmt.Sprintf(`{"Cluster":"test","Cell":"default","Args":[%q]}`, source)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func TestAgentCollectorRecovery(t *testing.T) {
	a, write := probeFixture(t)
	for _, mode := range []string{"passive", "standby"} {
		a.collector = newCollector(t.Context(), a, collectorConfig{mode: mode, intervals: collectionDefaults})
		if a.collector != nil || collectorRequest(a, "refresh", "jobs").Code != 403 || collectorRequest(a, "snapshot", "jobs").Code != 403 {
			t.Fatalf("%s started collection", mode)
		}
	}
	a.collector = newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	a.metrics = newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	c := a.collector
	s := c.sources["jobs"]
	if collectorRequest(a, "snapshot", "jobs").Code != 503 || collectorRequest(a, "refresh", "cancel").Code != 403 {
		t.Fatal("cold start or source validation")
	}
	write("bin/qstat", "#!/bin/sh\necho '<job_info/>'\n")
	a.slots <- struct{}{}
	done, ok := c.trigger("jobs")
	joined, again := c.trigger("jobs")
	if !ok || !again || joined != done {
		t.Fatal("refresh did not coalesce")
	}
	<-a.slots
	<-done
	first := s.read(time.Now())
	if first.Sequence != 1 || first.Stale || !strings.Contains(string(first.Data), `"by_owner":{}`) || !s.read(first.Collected.Add(2*s.interval)).Stale {
		t.Fatalf("%+v", first)
	}
	if collectorRequest(a, "refresh", "jobs").Code != 429 {
		t.Fatal("manual refresh not limited")
	}
	refresh := func() {
		s.mu.Lock()
		s.next = time.Time{}
		s.mu.Unlock()
		if collectorRequest(a, "refresh", "jobs").Code != 202 {
			t.Fatal("refresh not accepted")
		}
		s.mu.Lock()
		done := s.running
		s.mu.Unlock()
		if done != nil {
			<-done
		}
	}
	write("bin/qstat", "#!/bin/sh\necho '<job_info>'\n")
	refresh()
	failed := s.read(time.Now())
	if !failed.Stale || failed.Sequence != 1 || !failed.Collected.Equal(first.Collected) || string(failed.Data) != string(first.Data) || a.metrics.snapshots["jobs"].Load() != first.Collected.Unix() {
		t.Fatalf("lost last result: %+v", failed)
	}
	if _, ok := c.trigger("jobs"); ok {
		t.Fatal("failure retry not limited")
	}
	write("bin/qstat", "#!/bin/sh\necho '<job_info/>'\n")
	refresh()
	var recovered agentSnapshot
	w := collectorRequest(a, "snapshot", "jobs")
	if err := json.Unmarshal(w.Body.Bytes(), &recovered); err != nil || recovered.Sequence != 2 || recovered.Stale || recovered.RunID != a.runID || recovered.Agent != a.id || recovered.Source != "jobs" || !recovered.Collected.After(first.Collected) {
		t.Fatal(recovered, err)
	}
}

func activeFixture(t *testing.T) *gridAgent {
	a, write := probeFixture(t)
	a.slots = make(chan struct{}, 8)
	fixture := func(name string) string {
		data, err := os.ReadFile(filepath.Join("../tests/testdata/grid-engine", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write("bin/qstat", fixture("bin/lx-amd64/qstat"))
	write("bin/qhost", fixture("bin/lx-amd64/qhost"))
	write("snapshot.xml", fixture("snapshot.xml"))
	write("nodes.xml", fixture("nodes.xml"))
	a.clients.Env = append(os.Environ(), "SGE_ROOT="+a.root)
	write("bin/qconf", `#!/bin/sh
case "$1" in
 -sm) echo manager ;;
 -so) echo operator ;;
 -sc) exit 0 ;;
 -sql) echo compute.q ;;
 -sq) printf 'qname compute.q\nhostlist @compute\npriority 1\n' ;;
 -shgrpl) echo @compute ;;
 -shgrp_resolved) echo node1.example.com ;;
 *) exit 1 ;;
esac
`)
	a.collector = newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults, extras: []string{"gpu", "license_eda"}})
	a.collector.start()
	deadline := time.Now().Add(4 * time.Second)
	for source, want := range map[string]string{"jobs": `"active_jobs":2`, "nodes": `"used_processors":40`, "usage": `"total_slots":24`, "queues": `"name":"priority","value":"1"`, "roles": `"operators":["operator"]`, "groups": `"@compute":["node1.example.com"]`, "resources": "license_eda"} {
		s := a.collector.sources[source]
		for s.read(time.Now()).Sequence == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		result := s.read(time.Now())
		if result.Stale || !strings.Contains(string(result.Data), want) {
			t.Errorf("%s: %s", source, result.Data)
		}
	}
	return a
}

func TestAgentCollectorSources(t *testing.T) {
	a := activeFixture(t)
	var hosts collectedNodes
	if err := json.Unmarshal(a.collector.sources["nodes"].read(time.Now()).Data, &hosts); err != nil || hosts.ExtraHosts["gpu"] != 1 || hosts.Memory.ReportedHosts != 1 || len(hosts.Topology) != 1 {
		t.Fatal(hosts, err)
	}
}

func TestAgentCollectorScheduledRetry(t *testing.T) {
	a, write := probeFixture(t)
	// Use accelerated internal intervals without lowering the CLI minimum.
	intervals := map[string]time.Duration{"resources": time.Hour, "jobs": 150 * time.Millisecond}
	a.collector = newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: intervals})
	write("bin/qstat", "#!/bin/sh\nexit 1\n")
	write("bin/qconf", "#!/bin/sh\necho 'cpu cpu DOUBLE'\n")
	a.collector.start()
	s := a.collector.sources["jobs"]
	deadline := time.Now().Add(4 * time.Second)
	for {
		s.mu.Lock()
		failed := s.current.Stale && s.current.Sequence == 0
		s.mu.Unlock()
		if failed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no initial attempt")
		}
		time.Sleep(5 * time.Millisecond)
	}
	write("bin/qstat", "#!/bin/sh\necho '<job_info/>'\n")
	for time.Now().Before(deadline) {
		snap := s.read(time.Now())
		if snap.Sequence >= 1 && !snap.Stale {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no recovery on scheduled retry")
}

func TestAgentCollectorRejectsPartialResults(t *testing.T) {
	a, write := probeFixture(t)
	a.collector = newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	write("bin/qconf", `#!/bin/sh
case "$1" in
 -sm) echo manager ;;
 -so) echo 'unable to contact qmaster' >&2; exit 1 ;;
 -sql) echo 'main.q broken.q' ;;
 -sq) echo 'qname main.q'; echo 'hostlist host.example' ;;
 -shgrpl) echo '@compute' ;;
 -shgrp_resolved) exit 1 ;;
esac
`)
	for _, name := range []string{"queues", "groups", "roles"} {
		if _, err := a.collector.collect(t.Context(), name); err == nil {
			t.Fatalf("accepted partial %s", name)
		}
	}
}
