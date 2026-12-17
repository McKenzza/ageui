package main

import (
	"context"
	"net/http/httptest"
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
	app := &application{metrics: store, authenticate: func(string, string) (bool, error) {
		return false, &ldapFailure{stage: "bind", err: context.DeadlineExceeded}
	}}
	m := app.initMonitoring(cfg)
	app.sessions.start("token", "user", time.Now().Add(time.Hour))
	app.sessions.start("expired", "user", time.Now().Add(-time.Hour))
	app.sampleState(context.Background())
	_, err = app.authenticate("user", "secret")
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
