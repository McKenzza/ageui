package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentDiagnosticsMetadata(t *testing.T) {
	a := activeFixture(t)
	a.started = time.Now().Add(-time.Hour)
	for _, op := range []string{"hold", "jobs", "usage", "roles", "resources", "nodes", "nodes"} {
		a.recordFailure(op)
	}
	var h agentHealth
	a.addDiagnostics(&h, time.Now())
	if h.Uptime < 3600 || len(h.Sources) != 7 || len(h.Errors) != 5 || h.Errors[4].Operation != "nodes" {
		t.Fatal(h)
	}
	for key, source := range h.Sources {
		if source.Sequence == 0 || source.Collected == 0 || source.Stale {
			t.Error(key, source)
		}
	}
	raw, _ := json.Marshal(h)
	if strings.Contains(string(raw), "alice") || strings.Contains(string(raw), "by_owner") {
		t.Fatal("leaked snapshot")
	}
}

func TestAgentDiagnosticsSingle(t *testing.T) {
	var calls atomic.Int32
	c := snapshotClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/health" {
			t.Error("unexpected request", r.URL.Path)
		}
		json.NewEncoder(w).Encode(agentHealth{ID: "first", RunID: "secret", Mode: "active", Cluster: "test", Cell: "default", Protocol: "1", Ready: true, Qmaster: true,
			ClientVersion: "SGE 8.1.9 secret", Version: "v1.2.3", Accounting: "readable", Operations: []string{"jobs", "cancel", "secret"}, WriteActions: []string{"cancel"}, WriteQueues: []string{"build.q"},
			Errors: []agentFailure{{"secret", 123}, {"jobs", 125}}, Intervals: map[string]float64{"jobs": 30, "secret": 15},
			Sources: map[string]agentSourceStatus{"jobs": {Stale: true, Sequence: 3}, "secret": {}}})
	}))
	a := application{adminUsers: map[string]bool{"admin": true}}
	a.accounting.remote = c
	a.sessions.start("token", "admin", time.Now().Add(time.Hour))
	for range 2 {
		r := httptest.NewRequest("GET", "/api/admin/agents", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		var report agentReport
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "secret") || json.Unmarshal(w.Body.Bytes(), &report) != nil || len(report.Agents) != 1 {
			t.Fatal(w.Code, w.Body.String())
		}
		row := report.Agents[0]
		d := row.Details
		if !row.Selected || row.Success == 0 || d == nil || d.ClientVersion != "8.1.9" || !d.Sources["jobs"].Stale || len(d.Writes) != 1 || len(d.WriteActions) != 1 || len(d.WriteQueues) != 1 || d.WriteQueues[0] != "build.q" || len(d.Errors) != 1 {
			t.Fatal(row, d)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("uncached probe")
	}
}

func TestAgentDiagnosticsPool(t *testing.T) {
	first, second := &testEndpoint{id: "first"}, &testEndpoint{id: "second"}
	c := testPool(t, first, second)
	if _, err := c.connect(t.Context(), &backendConfig{}); err != nil {
		t.Fatal(err)
	}
	report := c.pool.report.Load()
	if len(report.Agents) != 2 || !report.Agents[0].Selected || report.Agents[1].Selected || report.Agents[0].Details == nil || !strings.Contains(strings.Join(report.Agents[0].Details.Reads, ","), "snapshot") {
		t.Fatal(report)
	}
	first.down.Store(true)
	if _, err := c.call(t.Context(), "jobs", agentRequest{}, 100); err != nil {
		t.Fatal(err)
	}
	next := c.pool.report.Load()
	if next.SwitchReason != "read" || next.SwitchAt == 0 || !next.Agents[1].Selected || next.Agents[0].Issue != "read" || next.Agents[0].Success == 0 || !report.Agents[0].Selected {
		t.Fatal(next)
	}
	a := application{}
	a.accounting.remote = c
	for range 3 {
		w := httptest.NewRecorder()
		a.serveAgents(w, httptest.NewRequest("GET", "/api/admin/agents", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"switch_reason":"read"`) {
			t.Fatal(w.Body.String())
		}
	}
	if second.probes.Load() != 2 {
		t.Fatal("view triggered probes")
	}
}
