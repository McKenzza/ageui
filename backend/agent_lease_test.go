package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentLeaseConfig(t *testing.T) {
	const key = "AGEUI_COLLECTOR_POSTGRES_DSN"
	for _, dsn := range []string{"", "  ", "invalid"} {
		t.Setenv(key, dsn)
		if _, err := openCollectorLease("coordinated"); err == nil {
			t.Fatal("accepted invalid coordinator")
		}
	}
	t.Setenv(key, "dbname=fixture connect_timeout=2")
	l, err := openCollectorLease("coordinated")
	if err != nil {
		t.Fatal(err)
	}
	defer l.db.Close()
	if os.Getenv(key) != "" {
		t.Fatal("DSN inherited by child processes")
	}
	if legacy, err := openCollectorLease("standby"); legacy != nil || err != nil {
		t.Fatal("legacy standby requires database")
	}
	a, _ := probeFixture(t)
	a.lease = l
	for _, op := range []string{"snapshot", "refresh", "jobs", "root", "metrics", "accounting-stat"} {
		if w := collectorRequest(a, op, "jobs"); w.Code != 503 {
			t.Fatalf("standby %s: %d", op, w.Code)
		}
	}
}

func TestAgentLeasePostgres(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ddl, err := os.ReadFile("agent_lease.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = db.Exec(string(ddl)); err != nil {
			t.Fatal(err)
		}
	}
	cluster := rand.Text()
	t.Cleanup(func() { db.Exec("DELETE FROM ageui_collector_lease WHERE cluster_id=$1", cluster) })
	cfg := collectorConfig{mode: "coordinated", intervals: map[string]time.Duration{"resources": time.Hour, "nodes": time.Second}}
	// Separate fixtures have no peer connection. Only PostgreSQL is shared.
	start := func(id string) (*gridAgent, func()) {
		a, write := probeFixture(t)
		a.cluster, a.id, a.runID = cluster, id, rand.Text()
		a.lease = &collectorLease{db: db}
		a.buffer = testBuffer(t, filepath.Join(t.TempDir(), "private"))
		write("bin/qconf", "#!/bin/sh\nexit 0\n")
		write("bin/qhost", `#!/bin/sh
echo poll >> "$BASE/polls"
echo '<qhost><host name="node.example"><hostvalue name="num_proc">8</hostvalue></host></qhost>'
`)
		a.clients.Env = append(os.Environ(), "BASE="+a.root)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); a.coordinate(ctx, cfg) }()
		stop := func() { cancel(); <-done }
		t.Cleanup(stop)
		return a, stop
	}
	wait := func(label string, limit time.Duration, fn func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
			if fn() {
				return
			}
		}
		t.Fatal(label)
	}
	polls := func(a *gridAgent) int {
		data, _ := os.ReadFile(filepath.Join(a.root, "polls"))
		return strings.Count(string(data), "poll\n")
	}
	batches := func(a *gridAgent) int {
		var n int
		if err := a.buffer.db.QueryRow("SELECT count(*) FROM batches").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	first, stopFirst := start("first")
	wait("initial metrics", 4*time.Second, func() bool { return batches(first) > 0 })
	second, _ := start("second")
	term := first.currentCollector()
	wait("renew lease beyond first expiry", 15*time.Second, func() bool { return batches(first) >= 11 })
	if term == nil || first.currentCollector() != term || polls(second) != 0 {
		t.Fatal("lease changed despite successful renewal")
	}
	// Hold the lease row to simulate an unresponsive coordinator.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("SELECT holder FROM ageui_collector_lease WHERE cluster_id=$1 FOR UPDATE", cluster); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	wait("collector did not stop", 8*time.Second, func() bool { return first.lease.current.Load() == nil })
	stopFirst()
	if polls(second) != 0 || second.currentCollector() != nil {
		t.Fatal("standby collected without a lease")
	}
	frozen := polls(first)
	time.Sleep(1200 * time.Millisecond)
	if frozen != polls(first) || polls(second) > 0 {
		t.Fatal("polled during outage")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	wait("replacement", 7*time.Second, func() bool { return batches(second) > 0 })
	recovered := time.Since(before)
	restarted, _ := start("first")
	wait("renewed collector", 5*time.Second, func() bool { return batches(second) >= 3 })
	if polls(restarted) != 0 || restarted.currentCollector() != nil {
		t.Fatal("former collector displaced holder")
	}
	var last, next int64
	if err := first.buffer.db.QueryRow("SELECT max(stamp) FROM batches").Scan(&last); err != nil {
		t.Fatal(err)
	}
	if err := second.buffer.db.QueryRow("SELECT min(stamp) FROM batches").Scan(&next); err != nil {
		t.Fatal(err)
	}
	if next <= last {
		t.Fatal("overlapping samples")
	}
	lost := polls(first) + polls(second) - batches(first) - batches(second)
	t.Logf("outage to recovery %v, duplicate polls %d, unbuffered polls %d, gap in 1s samples %d", recovered, polls(restarted), lost, next-last-1)
	if lost != 0 {
		t.Fatalf("unbuffered polls %d", lost)
	}
}

func TestAgentLeaseStandbyReport(t *testing.T) {
	coordinated := func(h *agentHealth) { h.Coordinated = true }
	client := testPool(t, &testEndpoint{id: "second", health: coordinated}, &testEndpoint{id: "first", health: coordinated})
	route, err := client.pool.start(t.Context(), "")
	if err != nil || route.index != 1 || !route.prepared {
		t.Fatal("could not select second address", err)
	}
	defer route.cancel()
	standby := client.pool.report.Load().Agents[0]
	if standby.Issue != "" || standby.Selected || standby.Details == nil || standby.Details.Mode != "standby" {
		t.Fatalf("healthy standby: %+v", standby)
	}
}

func TestAgentLeaseExpired(t *testing.T) {
	a, _ := probeFixture(t)
	a.lease = &collectorLease{}
	c := newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	expires := time.Now().Add(time.Minute)
	c.until.Store(&expires)
	a.lease.current.Store(c)
	m := newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	check := func(mode, value string) {
		t.Helper()
		h := a.probe(t.Context(), nil)
		if !h.Coordinated || h.Mode != mode {
			t.Fatal(h.Mode)
		}
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if !strings.Contains(w.Body.String(), `ageui_agent_collector_active{agent="a",cell="default",cluster="test"} `+value) {
			t.Fatal("wrong collector gauge")
		}
	}
	check("active", "1")
	past := time.Now().Add(-time.Second)
	c.until.Store(&past)
	check("standby", "0")
	if collectorRequest(a, "refresh", "nodes").Code != 503 {
		t.Fatal("expired lease accepted refresh")
	}
}

func TestAgentLeaseJournalResume(t *testing.T) {
	a, write := probeFixture(t)
	a.lease = &collectorLease{}
	a.journal = journalFixture(t, t.TempDir()+"/accounting", a)
	write("bin/qconf", "#!/bin/sh\nexit 0\n")
	const path = "default/common/accounting"
	const line = "q:n:g:alice:task:42:a:0:1:2:120:0:0:12\n"
	cfg := collectorConfig{intervals: map[string]time.Duration{"resources": time.Hour}}
	var previous string
	for i := 1; i <= 2; i++ {
		write(path, strings.Repeat(line, i))
		stop := a.startTerm(t.Context(), cfg, time.Now().Add(collectorBudget))
		c := a.currentCollector()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if a.journal.end.Load() == int64(i*len(line)) && c.sources["resources"].read(time.Now()).Sequence > 0 {
				break
			}
		}
		stop()
		snap := c.sources["resources"].read(time.Now())
		if snap.RunID == previous || snap.Sequence != 1 || a.journal.end.Load() != int64(i*len(line)) {
			t.Fatal("snapshot or journal not resumed", i)
		}
		previous = snap.RunID
		if _, err := c.collect(t.Context(), "resources"); err != context.Canceled {
			t.Fatal("inactive collector issued another command", err)
		}
		if a.currentCollector() != nil || collectorRequest(a, "snapshot", "resources").Code != 503 {
			t.Fatal("previous snapshot still available")
		}
	}
}
