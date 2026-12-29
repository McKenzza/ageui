package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMonitoringCachedState(t *testing.T) {
	cfg := backendConfig{metrics: metricsConfig{driver: "sqlite", write: true, sqlitePath: filepath.Join(t.TempDir(), "metrics.sqlite"), clusterID: "test"}}
	store, err := openMetrics(cfg.metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	app := &application{metrics: store, authenticate: func(string, string, memberships) (bool, string, error) {
		return false, "", &ldapFailure{stage: "bind", err: context.DeadlineExceeded}
	}}
	m := app.initMonitoring(cfg)
	app.sessions.start("token", "user", time.Now().Add(time.Hour))
	app.sessions.start("expired", "user", time.Now().Add(-time.Hour))
	app.sampleState(context.Background())
	_, _, err = app.authenticate("user", "secret", nil)
	m.observeDB("read", time.Now(), &err)
	if err := store.db.Close(); err != nil {
		t.Fatal(err)
	}
	check := func(expected ...string) {
		t.Helper()
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		for _, line := range expected {
			if !strings.Contains(w.Body.String(), line) {
				t.Errorf("missing %s", line)
			}
		}
	}
	check(`ageui_db_up{cluster="test",pool="metrics"} 1`, `ageui_auth_sessions_active{cluster="test"} 1`, `ageui_ldap_errors_total{cluster="test",reason="`, `ageui_ldap_requests_in_flight{cluster="test"} 0`, `ageui_db_timeouts_total{cluster="test",operation="read"} 1`)
	app.sampleState(context.Background())
	check(`ageui_db_up{cluster="test",pool="metrics"} 0`, `ageui_db_errors_total{cluster="test",operation="ping_metrics"} 1`)
}

func requireMetrics(t *testing.T, m *backendMetrics, lines ...string) {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, line := range lines {
		if !strings.Contains(w.Body.String(), "\n"+line+"\n") {
			t.Errorf("missing metric %s", line)
		}
	}
	for _, value := range []string{"private-node", "private-user", "private-queue", "secret-command"} {
		if strings.Contains(w.Body.String(), value) {
			t.Errorf("private label %q", value)
		}
	}
}

func TestClusterMonitoring(t *testing.T) {
	ctx := context.Background()
	cfg := metricsConfig{driver: "none", clusterID: "test"}
	dir := t.TempDir()
	ar, err := openHistoryArchive(ctx, cfg, filepath.Join(dir, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer ar.db.Close()
	app := &application{jobs: &jobCache{byOwner: map[string][]job{"private-user": {{Status: "running"}}}, updatedAt: time.Now()}, historyArchive: ar}
	app.queueUsage.slots = map[string]queueSlots{"private-queue": {Total: 12, Used: 7}}
	app.nodeStatus.snapshot.Nodes = []nodeStatus{{Name: "private-node"}}
	m := app.initMonitoring(backendConfig{metrics: cfg})
	g := gridEngine{monitor: m}
	expired, cancel := context.WithTimeout(ctx, 0)
	defer cancel()
	if err := g.runCommand(expired, "qstat", func() error { t.Fatal("expired command ran"); return nil }); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "accounting")
	if err := ar.importAccounting(ctx, path); err == nil {
		t.Fatal("missing source accepted")
	}
	if err := os.WriteFile(path, []byte("# comment\ninvalid\nq:host:group:private-user:name:1:acct:0:1700000000:1700000001:1700000002:0:0:1\npart"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ar.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := ar.page(ctx, "private-user", "", 20, historyFilters{summaryOnly: true}, 0, false); err != nil {
			t.Fatal(err)
		}
	}
	requireMetrics(t, m, `ageui_history_cache_requests_total{cluster="test",kind="summary",result="hit"} 1`, `ageui_history_cache_requests_total{cluster="test",kind="summary",result="miss"} 1`, `ageui_history_cache_entries{cluster="test"} 1`)
	app.sampleCluster(ctx)
	requireMetrics(t, m, `ageui_grid_engine_jobs{cluster="test",state="running"} 1`, `ageui_grid_engine_slots_used{cluster="test"} 7`, `ageui_grid_engine_snapshot_stale{cluster="test",source="nodes"} 1`, `ageui_grid_engine_command_timeouts_total{cluster="test",command="qstat"} 1`, `ageui_history_import_records_total{cluster="test"} 1`, `ageui_history_import_skipped_total{cluster="test"} 1`, `ageui_history_import_errors_total{cluster="test"} 1`, `ageui_accounting_lag_bytes{cluster="test"} 4`)
}
