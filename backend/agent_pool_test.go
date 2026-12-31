package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentOrigins(t *testing.T) {
	t.Setenv("AGEUI_AGENT_URL", "")
	t.Setenv("AGEUI_AGENT_URLS", "https://first,https://second:9443")
	var cfg agentConfig
	f := flag.NewFlagSet("backend", flag.ContinueOnError)
	cfg.register(f)
	if err := f.Parse([]string{"--gridengine-mode=remote", "--agent-ca=ca", "--agent-cert=cert", "--agent-key=key"}); err != nil || cfg.validate() != nil || cfg.origins()[1] != "https://second:9443" {
		t.Fatal(cfg, err)
	}
	for _, bad := range []string{"https://first,", "http://first,https://second", "https://one,https://ONE/", "https://one,https://user@two", "https://one,https://two/path", "https://one,https://two?", "https://one," + strings.Repeat("https://two,", 9)} {
		cfg.urls = bad
		if cfg.validate() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	cfg.url, cfg.urls = "https://single", "https://one,https://two"
	if cfg.validate() == nil {
		t.Fatal("ambiguous origins")
	}
}

type testEndpoint struct {
	id                    string
	down, dropReply       atomic.Bool
	writes, reads, probes atomic.Int32
	history               string
	health                func(*agentHealth)
}

func (e *testEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if e.down.Load() {
		panic(http.ErrAbortHandler)
	}
	var req agentRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.Cluster != "test" || req.Cell != "default" {
		w.WriteHeader(403)
		return
	}
	run := "run-" + e.id
	w.Header().Set(agentRunHeader, run)
	w.Header().Set(agentProtocolHeader, agentProtocol)
	op := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if op != "health" && r.Header.Get(agentRunHeader) != run {
		w.WriteHeader(409)
		return
	}
	switch op {
	case "health":
		e.probes.Add(1)
		h := agentHealth{ID: e.id, RunID: run, Mode: "standby", Ready: true, Alive: true, Qmaster: true, Cluster: "test", Cell: "default", Protocol: "1", Accounting: "readable", Operations: []string{"root", "accounting-stat", "accounting-read", "live", "health", "catalog-nodes", "catalog-queues", "membership"}}
		for _, operation := range agentOperations {
			h.Operations = append(h.Operations, operation.name)
		}
		if e.id == "first" {
			h.Mode = "active"
			h.Operations = append(h.Operations, "refresh", "snapshot")
		}
		if e.health != nil {
			e.health(&h)
		}
		json.NewEncoder(w).Encode(h)
	case "root":
		if e.id == "first" {
			w.Header().Set(snapshotHeader, "1")
		}
		json.NewEncoder(w).Encode("/fixture")
	case "accounting-stat":
		json.NewEncoder(w).Encode(agentInfo{Generation: "local-" + e.id, Bytes: int64(len(e.history))})
	case "accounting-read":
		if req.Generation != "local-"+e.id {
			w.WriteHeader(403)
			return
		}
		fmt.Fprint(w, e.history[req.Offset:req.Offset+int64(req.Length)])
	case "quotas":
		w.WriteHeader(502)
	case "jobs":
		e.reads.Add(1)
		fmt.Fprint(w, e.id)
	case "cancel":
		e.writes.Add(1)
		if e.dropReply.Load() {
			panic(http.ErrAbortHandler)
		}
	default:
		w.WriteHeader(403)
	}
}

func testPool(t *testing.T, first, second *testEndpoint) *agentClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/first/", first)
	mux.Handle("/second/", second)
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	client := &agentClient{http: server.Client(), cluster: "test", cell: "default"}
	client.pool = newAgentPool(*client, []string{server.URL + "/first", server.URL + "/second"})
	return client
}

func TestAgentPoolSwitch(t *testing.T) {
	ctx := t.Context()
	a, b := &testEndpoint{id: "first", history: "one\n"}, &testEndpoint{id: "second", history: "one\ntwo\n"}
	// Failover must also work during a rolling upgrade from agents without qquota.
	b.health = func(h *agentHealth) {
		h.Operations = slices.DeleteFunc(h.Operations, func(op string) bool { return op == "quotas" })
	}
	c := testPool(t, a, b)
	g, err := c.connect(ctx, &backendConfig{})
	if err != nil || !g.prepared {
		t.Fatal(err)
	}
	if _, err := c.call(ctx, "quotas", agentRequest{Args: []string{"alice"}}, quotaOutputLimit); err == nil {
		t.Fatal("missing quota client")
	}
	if data, err := c.call(ctx, "jobs", agentRequest{}, 100); err != nil || string(data) != "first" {
		t.Fatalf("quota failure changed agent: %s %v", data, err)
	}
	f, err := c.open(ctx, "accounting")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	modes := make(chan bool, 2)
	worker, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	go g.followAgent(worker, func(ctx context.Context, prepared bool) { modes <- prepared; <-ctx.Done() })
	if !<-modes {
		t.Fatal("primary not prepared")
	}
	a.down.Store(true)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			data, err := c.call(ctx, "jobs", agentRequest{}, 100)
			if err != nil || string(data) != "second" {
				t.Errorf("read %q: %v", data, err)
			}
		})
	}
	group.Wait()
	select {
	case mode := <-modes:
		if mode {
			t.Fatal("started standby collector")
		}
	case <-worker.Done():
		t.Fatal("worker did not switch")
	}
	stop()
	if _, err := f.ReadAt(make([]byte, 1), 0); !errors.Is(err, errAgentChanged) {
		t.Fatal(err)
	}
	next, err := c.open(ctx, "accounting")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if hash, err := archiveBoundary(next, 4); err != nil || hash == "" {
		t.Fatal(hash, err)
	}
	route := c.pool.current.Load()
	if b.probes.Load() != 2 || route.index != 1 || b.reads.Load() != 8 {
		t.Fatal("probe or retry fan-out", b.probes.Load(), b.reads.Load())
	}
	a.down.Store(false)
	if _, err := c.pool.selectRoute(ctx, route, false); !errors.Is(err, errNoAgent) {
		t.Fatal("no cooldown")
	}
	c.pool.next = time.Time{}
	if still, err := c.pool.selectRoute(ctx, route, false); err != nil || still != route {
		t.Fatal("switched to a lagging primary", err)
	}
	a.history = b.history
	c.pool.next = time.Time{}
	recovered, err := c.pool.selectRoute(ctx, route, false)
	if err != nil || recovered.index != 0 {
		t.Fatal("primary did not recover", err)
	}
}

func TestAgentPoolIncompatible(t *testing.T) {
	for _, test := range []string{"scope", "version", "rights", "actions", "queues", "history", "active", "offline"} {
		t.Run(test, func(t *testing.T) {
			a, b := &testEndpoint{id: "first", history: "one"}, &testEndpoint{id: "second", history: "one"}
			b.health = func(h *agentHealth) {
				switch test {
				case "scope":
					h.Cluster = "other"
				case "version":
					h.Protocol = "2"
				case "actions":
					h.WriteActions = []string{"queue-state:-d"}
				case "queues":
					h.WriteQueues = []string{"other.q"}
				case "rights":
					h.Operations = h.Operations[:len(h.Operations)-1]
				case "active":
					h.Mode = "active"
				}
			}
			if test == "history" {
				b.history = "two"
			}
			if test == "offline" {
				b.down.Store(true)
			}
			c := testPool(t, a, b)
			if _, err := c.connect(t.Context(), &backendConfig{}); err != nil {
				t.Fatal(err)
			}
			a.down.Store(true)
			if _, err := c.call(t.Context(), "jobs", agentRequest{}, 100); err == nil || b.reads.Load() != 0 {
				t.Fatal("accepted incompatible reserve")
			}
		})
	}
}

func TestAgentPoolNoMutationReplay(t *testing.T) {
	for _, after := range []bool{false, true} {
		a, b := &testEndpoint{id: "first"}, &testEndpoint{id: "second"}
		c := testPool(t, a, b)
		if _, err := c.connect(t.Context(), &backendConfig{}); err != nil {
			t.Fatal(err)
		}
		a.down.Store(!after)
		a.dropReply.Store(after)
		if _, err := c.call(t.Context(), "cancel", agentRequest{Args: []string{"42"}}, 100); !errors.Is(err, errAgentUncertain) {
			t.Fatal(err)
		}
		if (a.writes.Load() == 1) != after || b.writes.Load() != 0 {
			t.Fatal("mutation replayed")
		}
	}
	for _, op := range agentOperations {
		if agentRead(op.name) != (op.grant == "") {
			t.Fatal(op.name)
		}
	}
}

func TestAgentQueueReadBack(t *testing.T) {
	disabled, enabled := "d", ""
	plan := adminPlan{Action: "disable-queues", Targets: []nodeQueue{{Name: "build.q@first.example.org"}, {Name: "build.q@second.example.org"}}}
	nodes := []nodeStatus{
		{Name: "first.example.org", Queues: []nodeQueue{{Name: "build.q", State: &disabled}}},
		{Name: "second.example.org", Queues: []nodeQueue{{Name: "build.q", State: &enabled}}},
	}
	if plan.observedQueueChanges(nodes) != 1 {
		t.Fatal("partial queue change not detected")
	}
}

func TestAgentPoolRestartFence(t *testing.T) {
	a, _ := probeFixture(t)
	client := snapshotClient(t, a)
	client.runID = "previous"
	if _, err := client.call(t.Context(), "root", agentRequest{}, 4096); !errors.Is(err, errAgentChanged) {
		t.Fatal(err)
	}
	client.runID = a.runID
	if _, err := client.call(t.Context(), "root", agentRequest{}, 4096); err != nil {
		t.Fatal(err)
	}
}

func TestAgentPoolNoReachableOrigin(t *testing.T) {
	a, b := &testEndpoint{id: "first"}, &testEndpoint{id: "second"}
	a.down.Store(true)
	b.down.Store(true)
	c := testPool(t, a, b)
	if _, err := c.connect(t.Context(), &backendConfig{}); !errors.Is(err, errNoAgent) {
		t.Fatal(err)
	}
}
