package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIConfig(t *testing.T) {
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	t.Setenv("AGEUI_API_PER_IP", "bad")
	t.Setenv("AGEUI_HISTORY_PER_USER", "27")
	t.Setenv("AGEUI_REPORT_TIMEOUT", "4s")
	t.Setenv("AGEUI_BACKEND_TLS_CERT_FILE", "")
	t.Setenv("AGEUI_BACKEND_TLS_KEY_FILE", "")
	if _, err := parse(); err == nil {
		t.Fatal("accepted invalid IP limit")
	}
	cfg, err := parse("--api-per-ip=90", "--grid-max-concurrent=3", "--tls-key-file=key", "--tls-cert-file=cert")
	if err != nil || cfg.api.perIP != 90 || cfg.api.gridMax != 3 || cfg.api.history != 27 || cfg.api.reportTimeout != 4*time.Second || cfg.tlsCert != "cert" || cfg.tlsKey != "key" {
		t.Fatal(cfg.api, err)
	}
	t.Setenv("AGEUI_API_PER_IP", "")
	for _, bad := range []string{"--api-per-user=0", "--history-timeout=0", "--report-timeout=-1s", "--history-max-concurrent=-2", "--tls-key-file=key", "--tls-cert-file=cert"} {
		if _, err := parse(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func limitedApp(cfg apiConfig) *application {
	app := &application{origin: localOrigin, limits: newAPILimits(cfg, defaultLoginConfig().proxies), queues: []string{"test"}}
	for _, token := range []string{"alice", "bob"} {
		app.sessions.start(token, token, time.Now().Add(time.Hour))
	}
	return app
}

func apiGet(t *testing.T, app *application, ip, user, path string, want int) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = "127.0.0.1:8000"
	r.Header.Set("X-Forwarded-For", ip)
	if user != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: user})
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d %s, want %d", user, path, w.Code, w.Body.String(), want)
	}
	if want == 429 && (w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "api_rate_limited")) {
		t.Fatal(w.Header(), w.Body.String())
	}
}

func TestAPIQuotas(t *testing.T) {
	cfg := defaultAPIConfig()
	cfg.perIP = 2
	cfg.perUser = 1
	app := limitedApp(cfg)
	apiGet(t, app, "192.0.2.1", "", "/api/queues", 401)
	apiGet(t, app, "192.0.2.1", "alice", "/api/queues", 200)
	apiGet(t, app, "192.0.2.1", "bob", "/api/queues", 429)
	apiGet(t, app, "192.0.2.2", "alice", "/api/queues", 429)
	apiGet(t, app, "192.0.2.2", "bob", "/api/queues", 200)
	r := httptest.NewRequest("POST", "/api/logout", nil)
	r.RemoteAddr = "127.0.0.1:8000"
	r.Header.Set("X-Forwarded-For", "192.0.2.1")
	r.Header.Set("Origin", app.origin)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "alice"})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if _, ok := app.sessions.owner("alice"); ok || w.Code != 204 {
		t.Fatal("could not end throttled session")
	}
}

func TestHistoryLimits(t *testing.T) {
	cfg := defaultAPIConfig()
	cfg.history, cfg.reports, cfg.historyMax = 1, 1, 1
	cfg.historyTimeout = 10 * time.Millisecond
	app := limitedApp(cfg)
	ip := "192.0.2.1"
	// A busy tail index must respect the request deadline and release the reader.
	app.accounting.readGate() <- struct{}{}
	apiGet(t, app, ip, "alice", "/api/jobs/history", 504)
	<-app.accounting.readGate()
	apiGet(t, app, ip, "alice", "/api/jobs/history/42", 429)
	apiGet(t, app, ip, "alice", "/api/search?q=42", 429)
	apiGet(t, app, ip, "alice", "/api/jobs/history/report", 404)
	apiGet(t, app, ip, "alice", "/api/jobs/history/report", 429)
	app.limits.readers <- struct{}{}
	apiGet(t, app, ip, "bob", "/api/jobs/history", 429)
	apiGet(t, app, ip, "alice", "/api/jobs/history/import", 404)
	apiGet(t, app, ip, "alice", "/api/queues", 200)
	<-app.limits.readers
}

func TestRateWindowConcurrent(t *testing.T) {
	var counter requestCounter[string]
	var accepted atomic.Int32
	var wg sync.WaitGroup
	now := time.Now()
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if counter.take("user", 12, now) == 0 {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 12 || counter.take("user", 12, now.Add(time.Minute)) != 0 {
		t.Fatal(accepted.Load())
	}
}

func TestGridCommandCapacity(t *testing.T) {
	g := &gridEngine{commands: make(chan struct{}, 1)}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- g.commands.Run(context.Background(), func() error { close(started); <-release; return nil })
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	err := g.commands.Run(ctx, func() error { t.Error("ran command while full"); return nil })
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) || <-done != nil {
		t.Fatal(err)
	}
	if err := g.commands.Run(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestReportWaitDeadline(t *testing.T) {
	ctx := context.Background()
	archive, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "test"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer archive.db.Close()
	archive.status = archiveStatus{State: "ready", Percent: 100}
	archive.db.SetMaxOpenConns(1)
	conn, err := archive.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cfg := defaultAPIConfig()
	cfg.reportTimeout = 25 * time.Millisecond
	app := limitedApp(cfg)
	app.historyArchive = archive
	path := "/api/jobs/history/report?from=2026-01-01&until=2026-02-01"
	apiGet(t, app, "192.0.2.1", "alice", path, 504)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	apiGet(t, app, "192.0.2.1", "alice", path, 200)
}

func TestDefaultAPIPollingBudget(t *testing.T) {
	// Three tabs behind one frontend. Each polls jobs, queue usage, nodes,
	// events and import status, and runs five pairs of page/count queries.
	app := limitedApp(defaultAPIConfig())
	app.jobs = &jobCache{}
	app.accountingFile = t.TempDir() + "/accounting"
	if err := os.WriteFile(app.accountingFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	app.accountingBytes = defaultHistoryBytes
	for range 3 {
		for range 5 {
			for _, path := range []string{"/api/jobs", "/api/queues/usage", "/api/nodes/status", "/api/events", "/api/jobs/history?pagination=cursor", "/api/jobs/history"} {
				apiGet(t, app, "192.0.2.1", "alice", path, 200)
			}
			apiGet(t, app, "192.0.2.1", "alice", "/api/jobs/history/import", 404)
		}
	}
}
