package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ageui/internal/gridengine"
)

func snapshotClient(t testing.TB, h http.Handler) *agentClient {
	server := httptest.NewTLSServer(h)
	t.Cleanup(server.Close)
	return &agentClient{http: server.Client(), origin: server.URL, cluster: "test", cell: "default"}
}

func TestAgentSnapshotCursor(t *testing.T) {
	a := activeFixture(t)
	c := snapshotClient(t, a)
	cfg := backendConfig{}
	cfg.api.gridMax = 2
	g, err := c.connect(t.Context(), &cfg)
	if err != nil || !g.prepared {
		t.Fatal(g, err)
	}
	var s snapshotCursor
	data, err := g.preparedJobs(t.Context(), &s)
	direct, liveErr := g.jobs(t.Context())
	if err != nil || liveErr != nil || !reflect.DeepEqual(data.ByOwner, direct) {
		t.Fatal(data, err, direct, liveErr)
	}
	cache := jobCache{byOwner: data.ByOwner, activeCount: data.Active, updatedAt: s.Collected}
	response := func(cache *jobCache) string {
		app := application{jobs: cache}
		app.sessions.start("snapshot-test", "alice", time.Now().Add(defaultSessionTTL))
		req := httptest.NewRequest(http.MethodGet, "/api/jobs?user=bob", nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "snapshot-test"})
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		var rows []job
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &rows) != nil || !reflect.DeepEqual(rows, direct["alice"]) || rec.Header().Get("X-AgeUI-Cluster-Active-Jobs") != "2" || rec.Header().Get("X-AgeUI-Jobs-Updated-At") != s.Collected.UTC().Format(time.RFC3339) {
			t.Fatal(rec.Code, rec.Header(), rows)
		}
		return rec.Body.String()
	}
	_, count := summarizeQueueJobs(direct)
	if response(&cache) != response(&jobCache{byOwner: direct, activeCount: count, updatedAt: s.Collected}) {
		t.Fatal("jobs API differs")
	}
	src := a.collector.sources["jobs"]
	change := func(fn func(*agentSnapshot)) { src.mu.Lock(); defer src.mu.Unlock(); fn(&src.current) }
	change(func(v *agentSnapshot) { v.Stale = true })
	if changed, err := s.read(t.Context(), c, "jobs", &data); err != nil || changed || !s.Stale || s.Data != nil {
		t.Fatal(changed, err, s)
	}
	change(func(v *agentSnapshot) { v.RunID = "restart"; v.Stale = false; v.Sequence = 2 })
	if changed, err := s.read(t.Context(), c, "jobs", &collectedJobs{}); err != nil || !changed || s.Stale {
		t.Fatal(changed, err, s)
	}
	for _, bad := range []func(*agentSnapshot){
		func(v *agentSnapshot) { v.Sequence = 1 },
		func(v *agentSnapshot) { v.Cell = "other" },
		func(v *agentSnapshot) { v.Cluster = "other" },
		func(v *agentSnapshot) { v.Source = "nodes" },
		func(v *agentSnapshot) { v.Data = json.RawMessage("{}") },
	} {
		change(func(v *agentSnapshot) {
			*v = s.agentSnapshot
			v.Sequence++
			v.Data = json.RawMessage(`{"by_owner":{},"queues":{}}`)
			bad(v)
		})
		if _, err := s.read(t.Context(), c, "jobs", &collectedJobs{}); err == nil || s.Sequence != 2 {
			t.Fatal("invalid snapshot advanced cursor")
		}
	}
}

func TestAgentLegacyRemote(t *testing.T) {
	a, write := probeFixture(t)
	write("bin/qstat", "#!/bin/sh\necho '<job_info/>'\n")
	c := snapshotClient(t, a)
	cfg := backendConfig{}
	cfg.api.gridMax = 1
	g, err := c.connect(t.Context(), &cfg)
	if err != nil || g.prepared || g.remote != c {
		t.Fatal(g, err)
	}
	if _, err := g.jobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	write("bin/qstat", "#!/bin/sh\nexit 1\n")
	if _, err := g.jobs(t.Context()); err == nil {
		t.Fatal("lost remote error")
	}
	incompatible := snapshotClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set(snapshotHeader, "2"); a.ServeHTTP(w, r) }))
	if _, err := incompatible.connect(t.Context(), &cfg); err == nil {
		t.Fatal("accepted unsupported version")
	}
}

func TestAgentSnapshotMetrics(t *testing.T) {
	a := activeFixture(t)
	c := snapshotClient(t, a)
	store, err := openMetrics(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "metrics.db"), write: true, clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	store.agentSamples = true
	app := application{jobs: &jobCache{}, metrics: store}
	now := time.Now().UTC().Truncate(time.Minute).Add(3 * time.Second)
	for _, offset := range []time.Duration{0, 0, 5 * time.Second} {
		src := a.collector.sources["usage"]
		src.mu.Lock()
		src.current.Collected = now.Add(offset)
		if offset != 0 {
			src.current.Sequence++
		}
		src.mu.Unlock()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		app.watchUsage(ctx, c, func(ctx context.Context, at time.Time, slots map[string]queueSlots) {
			app.collectQueueMetrics(ctx, at, slots)
			cancel()
		})
		cancel()
	}
	samples, err := store.history(t.Context(), queueMetricKind, "compute.q", now.Unix(), now.Add(time.Minute).Unix())
	if err != nil || len(samples) != 2 || samples[0].SampledAt != now.Unix() || samples[1].SampledAt != now.Unix()+5 {
		t.Fatal(samples, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	app.watchNodes(ctx, c, []string{"gpu"}, func(ctx context.Context, at time.Time, nodes []nodeStatus) {
		if !at.Equal(a.collector.sources["nodes"].read(time.Now()).Collected) {
			t.Error("wrong sample time")
		}
		cancel()
	})
	nodes := app.nodeStatus.current(nil)
	if nodes.UpdatedAt == nil || len(nodes.Nodes) == 0 || nodes.Nodes[0].Topology.CPU == "" {
		t.Fatal(nodes)
	}
	for _, node := range nodes.Nodes {
		if _, ok := node.ExtraResources["license_eda"]; ok {
			t.Fatal("unexpected extra")
		}
	}
}

// Compare two remote readers of one unchanged fixture. Include both ends of TLS
// in allocations, and count only HTTP response bodies for traffic.
func BenchmarkAgentSnapshot(b *testing.B) {
	root, err := filepath.Abs("../tests/testdata/grid-engine")
	if err != nil {
		b.Fatal(err)
	}
	clients, err := gridengine.Discover(b.Context(), root, "default")
	if err != nil {
		b.Fatal(err)
	}
	a := &gridAgent{clients: clients, root: root, id: "test", runID: "one", cluster: "test", cell: "default", slots: make(chan struct{}, 2)}
	a.collector = newCollector(b.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	done, _ := a.collector.trigger("jobs")
	<-done
	for _, mode := range []string{"direct", "full", "unchanged"} {
		b.Run(mode, func(b *testing.B) {
			var size, commands atomic.Int64
			c := snapshotClient(b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/jobs" {
					commands.Add(1)
				}
				rec := httptest.NewRecorder()
				a.ServeHTTP(rec, r)
				size.Add(int64(rec.Body.Len()))
				for key, val := range rec.Header() {
					w.Header()[key] = val
				}
				w.WriteHeader(rec.Code)
				w.Write(rec.Body.Bytes())
			}))
			g := gridEngine{remote: c, qstat: "/remote/qstat", commands: make(chan struct{}, 2)}
			var readers [2]snapshotCursor
			for i := range readers {
				if _, err := g.preparedJobs(b.Context(), &readers[i]); err != nil {
					b.Fatal(err)
				}
			}
			size.Store(0)
			commands.Store(0)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := range readers {
					var err error
					if mode == "direct" {
						_, err = g.jobs(b.Context())
					} else {
						if mode == "full" {
							readers[j] = snapshotCursor{}
						}
						_, err = g.preparedJobs(b.Context(), &readers[j])
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(size.Load())/float64(b.N), "body-B/op")
			b.ReportMetric(float64(commands.Load())/float64(b.N), "qstat/op")
		})
	}
}

func TestAgentSnapshotWorkers(t *testing.T) {
	a := activeFixture(t)
	c := snapshotClient(t, a)
	g := &gridEngine{remote: c, prepared: true, qstat: "/remote/qstat", commands: make(chan struct{}, 2)}
	leader := application{jobs: &jobCache{query: g.jobs}}
	follower := application{jobs: &jobCache{}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	workers.Go(func() { leader.jobs.watchPrepared(ctx, g) })
	workers.Go(func() { leader.watchHosts(ctx, c) })
	for _, app := range []*application{&leader, &follower} {
		workers.Go(func() { g.watchRoles(ctx, &app.roles, true) })
	}
	for {
		membership, ok := leader.queueHosts.lookup("compute.q")
		jobs, stale, _, count := leader.jobs.forOwner("alice")
		if ok && membership.Complete && len(membership.Hosts) == 1 && membership.Parameters["priority"] == "1" && len(jobs) == 1 && !stale && count == 2 && leader.roles.Load().role("manager") == "manager" && follower.roles.Load().role("operator") == "operator" {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("workers did not converge", membership, jobs, count)
		}
		time.Sleep(5 * time.Millisecond)
	}
	published, _ := leader.captureSnapshot()
	follower.installSnapshot(published)
	if rows, stale, at, count := follower.jobs.forOwner("alice"); len(rows) != 1 || stale || count != 2 || !at.Equal(a.collector.sources["jobs"].read(time.Now()).Collected) {
		t.Fatal(rows, stale, at, count)
	}
	if err := os.WriteFile(filepath.Join(a.root, "snapshot.xml"), []byte("<job_info/>"), 0600); err != nil {
		t.Fatal(err)
	}
	if !leader.jobs.waitForRefresh(ctx) {
		t.Fatal("manual refresh timed out")
	}
	if rows, stale, _, count := leader.jobs.forOwner("alice"); len(rows) != 0 || stale || count != 0 {
		t.Fatal("manual refresh returned cached data")
	}
}
