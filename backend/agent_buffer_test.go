package main

import (
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testBuffer(t *testing.T, dir string) *metricBuffer {
	t.Helper()
	b, err := openMetricBuffer(dir, "test", "default", "a")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.db.Close() })
	return b
}

func TestAgentBufferReplay(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	a, _ := probeFixture(t)
	a.buffer = testBuffer(t, dir)
	c := newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	a.collector = c
	start := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	// No consumer for two hours of synthetic samples.
	for i := range 120 {
		c.bufferMetrics(collectedNodes{Nodes: []nodeStatus{{Name: "host.example", Load: fmt.Sprint(i)}}}, start.Add(time.Duration(i)*time.Minute))
	}
	c.bufferMetrics(collectedUsage{Queues: map[string]queueSlots{"all.q": {Used: 2}}}, time.Now())
	if a.buffer.used.Load() == 0 || a.buffer.lost.Load() != 0 {
		t.Fatal(a.buffer.status())
	}
	a.buffer.db.Close()
	a.buffer = testBuffer(t, dir)
	var drop atomic.Bool
	drop.Store(true)
	client := snapshotClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/metrics-ack" && drop.Swap(false) {
			w.WriteHeader(503)
			return
		}
		a.ServeHTTP(w, r)
	}))
	ctx := t.Context()
	engine, err := client.connect(ctx, &backendConfig{})
	if err != nil || !engine.remote.buffered {
		t.Fatal("missing buffer capability", err)
	}
	var h agentHealth
	a.addDiagnostics(&h, time.Now())
	if h.Buffer == nil || h.Buffer.Bytes == 0 {
		t.Fatal("buffer diagnostics missing")
	}
	wrong := *client
	wrong.cluster = "another"
	if _, err := wrong.call(ctx, "metrics", agentRequest{}, bufferMaxBody); err == nil {
		t.Fatal("cross-cluster request succeeded")
	}

	cfg := metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "history.db"), write: true, clusterID: "test"}
	open := func() *metricsStore {
		s, err := openMetrics(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s.agentSamples = true
		t.Cleanup(func() { s.db.Close() })
		return s
	}
	s := open()
	s.db.Close()
	if _, err := s.replayBatch(ctx, client); err == nil || !drop.Load() {
		t.Fatal("ack before commit")
	}
	s = open()
	if _, err := s.replayBatch(ctx, client); err == nil || drop.Load() {
		t.Fatal("missing failed acknowledgement", err)
	}
	s.db.Close()
	s = open()
	for i := range 122 {
		more, err := s.replayBatch(ctx, client)
		if err != nil || more != (i < 121) {
			t.Fatal(i, more, err)
		}
	}
	rows, err := s.db.QueryContext(ctx, "SELECT sampled_at FROM ageui_metric_samples WHERE kind='node' ORDER BY sampled_at")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for i := range 120 {
		var stamp int64
		if !rows.Next() || rows.Scan(&stamp) != nil || stamp != start.Unix()+int64(i)*60 {
			t.Fatal(i, stamp)
		}
	}
	if rows.Next() || rows.Err() != nil || a.buffer.used.Load() != 0 {
		t.Fatal("duplicate or pending samples")
	}
}

func TestAgentBufferLimits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	a, _ := probeFixture(t)
	b := testBuffer(t, dir)
	a.buffer = b
	c := newCollector(t.Context(), a, collectorConfig{mode: "active", intervals: collectionDefaults})
	a.collector = c
	if b.limit != 1<<30 {
		t.Fatal(b.limit)
	}
	var pages int
	if err := b.db.QueryRow("PRAGMA max_page_count").Scan(&pages); err != nil || pages != 262144 {
		t.Fatal(pages, err)
	}
	b.limit = 8192
	nodes := make([]nodeStatus, 501)
	for i := range nodes {
		nodes[i].Name = fmt.Sprint(i)
	}
	c.bufferMetrics(collectedNodes{Nodes: nodes}, time.Now())
	if b.lost.Load() != 500 || b.used.Load() != 8192 {
		t.Fatal(b.status())
	}
	if err := b.update(t.Context(), time.Now().Add(25*time.Hour), 0, metricBatch{}, nil); err != nil || b.evicted.Load() != 500 || b.lost.Load() != 501 || b.used.Load() != 0 {
		t.Fatal(err, b.status())
	}
	// Force SQLITE_FULL without filling the machine's disk.
	if _, err := b.db.Exec("PRAGMA max_page_count=1"); err != nil {
		t.Fatal(err)
	}
	for i := range nodes {
		nodes[i].Name = rand.Text() + rand.Text()
	}
	b.limit = bufferLimit
	c.bufferMetrics(collectedNodes{Nodes: nodes}, time.Now())
	if b.lost.Load() != 1002 {
		t.Fatal(b.status())
	}
	m := newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `ageui_agent_buffer_lost_records_total{agent="a",cell="default",cluster="test"} 1002`) {
		t.Fatal("missing loss counter")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := openMetricBuffer(dir, "test", "default", "a"); err == nil {
		t.Fatal("public directory")
	}
}
