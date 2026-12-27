package main

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDiagnosticSample(t *testing.T) {
	a := &application{}
	m := a.initMonitoring(backendConfig{})
	m.Begin(httptest.NewRequest("GET", "/api/jobs", nil))(503, 10, 40*time.Millisecond)
	m.duration.WithLabelValues("qstat").Observe(.125)
	m.stale.WithLabelValues("jobs").Set(1)
	m.ldapErrors.WithLabelValues("private").Inc()
	a.sessions.entries.Store("private", session{expiresAt: time.Now().Add(time.Hour)})
	a.sampleState(context.Background())
	s := m.diagnosticSample(context.Background())
	if s["http_errors_total"][""] != 1 || s["http_percentile_seconds"]["p95"] < .04 {
		t.Fatal(s)
	}
	if s["grid_engine_command_duration_seconds"]["qstat"] != .125 || s["grid_engine_snapshot_stale"]["jobs"] != 1 || s["auth_sessions_active"][""] != 1 || s["ldap_errors_total"] != nil {
		t.Fatal(s)
	}
}

func TestDiagnosticRates(t *testing.T) {
	last := &diagnosticSample{time.Now(), systemMetrics{"accounting_size_bytes": {"": 500}, "accounting_committed_bytes": {"": 100}}}
	s := systemMetrics{"accounting_size_bytes": {"": 500}, "accounting_committed_bytes": {"": 200}, "history_import_records_total": {"": 50}, "http_requests_total": {"": 20}}
	s.rates(last, last.At.Add(10*time.Second))
	if s["import_remaining_seconds"][""] != 30 || s["import_records_per_second"][""] != 5 || s["http_rate"][""] != 2 {
		t.Fatal(s)
	}
	reset := systemMetrics{"accounting_size_bytes": {"": 300}, "accounting_committed_bytes": {"": 50}}
	reset.rates(last, last.At.Add(10*time.Second))
	if reset["import_remaining_seconds"] != nil {
		t.Fatal("estimated after rotation")
	}
}
