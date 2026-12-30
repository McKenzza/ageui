package main

import (
	"crypto/tls"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentMonitoringCachedState(t *testing.T) {
	a, write := probeFixture(t)
	a.metrics = newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	m := a.metrics
	scrape := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	check := func(body string, samples ...string) {
		t.Helper()
		for _, s := range samples {
			if !strings.Contains(body, "\n"+s+"\n") {
				t.Errorf("missing sample: %s", s)
			}
		}
	}
	const labels = `agent="a",cell="default",cluster="test"`
	check(scrape(), "ageui_ready 0", "ageui_agent_last_success_timestamp_seconds{"+labels+"} 0", "ageui_agent_certificate_remaining_seconds{"+labels+`,role="client"} NaN`)
	a.pollHealth(t.Context())
	before := scrape()
	check(before, "ageui_ready 1", "ageui_agent_qmaster_up{"+labels+"} 1", "ageui_agent_command_duration_seconds_count{"+labels+`,operation="probe-qmaster"} 1`)
	write("bin/qconf", "#!/bin/sh\nexit 1\n")
	// Changing the client must have no effect until the next background poll.
	check(scrape(), "ageui_ready 1", "ageui_agent_qmaster_up{"+labels+"} 1", "ageui_agent_command_duration_seconds_count{"+labels+`,operation="probe-qmaster"} 1`)
	a.pollHealth(t.Context())
	after := scrape()
	check(after, "ageui_ready 0", "ageui_agent_qmaster_up{"+labels+"} 0", "ageui_agent_command_errors_total{"+labels+`,operation="probe-qmaster"} 1`)
	for _, line := range strings.Split(before, "\n") {
		if strings.HasPrefix(line, "ageui_agent_last_success_timestamp_seconds{") {
			if strings.HasSuffix(line, " 0") || !strings.Contains(after, line+"\n") {
				t.Errorf("lost last success %s", line)
			}
		}
	}
}

func TestAgentMonitoringSources(t *testing.T) {
	a, write := probeFixture(t)
	a.metrics = newAgentMetrics(a, &tls.Certificate{Leaf: a.certificate})
	write("bin/qstat", "#!/bin/sh\nexit 0\n")
	query := func(op string, args ...string) {
		t.Helper()
		if _, err := a.dispatch(t.Context(), op, agentRequest{Args: args}); err != nil {
			t.Fatal(err)
		}
	}
	query("jobs", "private-user")
	query("job", "91234567")
	jobs := a.metrics.snapshots["jobs"]
	if jobs.Load() != 0 {
		t.Fatal("private reads refreshed the cluster snapshot")
	}
	query("jobs", "*")
	query("usage")
	query("nodes", "cpu")
	for name, stamp := range a.metrics.snapshots {
		if stamp.Load() == 0 {
			t.Errorf("%s not observed", name)
		}
	}
	stale := time.Now().Add(-5 * time.Minute).Unix()
	jobs.Store(stale)
	write("bin/qstat", "#!/bin/sh\nexit 1\n")
	if _, err := a.dispatch(t.Context(), "jobs", agentRequest{Args: []string{"*"}}); err == nil || jobs.Load() != stale {
		t.Fatal("failed command refreshed the snapshot")
	}
	w := httptest.NewRecorder()
	a.metrics.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	if strings.Contains(body, "private-user") || strings.Contains(body, "91234567") || !strings.Contains(body, `ageui_agent_command_errors_total{agent="a",cell="default",cluster="test",operation="jobs"} 1`) {
		t.Fatal("unexpected command labels or error count")
	}
}
