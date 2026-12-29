package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ageui/internal/logging"
)

func captureSecurityLogs(app *application) (http.Handler, *bytes.Buffer) {
	logs := new(bytes.Buffer)
	return logging.Access(slog.New(slog.NewJSONHandler(logs, nil)), app, true), logs
}

func verifyEvent(t *testing.T, logs *bytes.Buffer, name string, fields map[string]any) {
	t.Helper()
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		if event["msg"] != name || event["request_id"] == nil {
			continue
		}
		matches := true
		for key, value := range fields {
			if event[key] != value {
				matches = false
				break
			}
		}
		if matches {
			return
		}
	}
	t.Errorf("missing %s event with fields %v", name, fields)
}

func TestSecurityLog(t *testing.T) {
	cfg := defaultAPIConfig()
	cfg.perIP = 3
	app := &application{origin: localOrigin, limits: newAPILimits(cfg, defaultLoginConfig().proxies), jobs: &jobCache{byOwner: map[string][]job{"bob": {{ID: 42}}}}, authenticate: func(string, string, memberships) (bool, string, error) { return false, "", nil }}
	app.sessions.start("secret-session", "alice", time.Now().Add(time.Hour))
	handler, logs := captureSecurityLogs(app)
	send := func(method, path, origin string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, path+"?token=secret-query", strings.NewReader("username=secret-attempt&password=secret-password"))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Forwarded-For", "192.0.2.5")
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if path != "/api/login" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "secret-session"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d", path, w.Code, status)
		}
	}
	send("POST", "/api/login", localOrigin, 401)
	send("GET", "/api/jobs/42", "", 404)
	send("POST", "/api/jobs/refresh", "https://secret-origin.example", 403)
	send("GET", "/api/jobs", "", 429)
	send("POST", "/api/logout", "", 403)
	send("POST", "/api/logout", localOrigin, 204)
	if strings.Contains(logs.String(), "secret-") {
		t.Fatal("sensitive request data logged")
	}
	verifyEvent(t, logs, "ldap_login", map[string]any{"result": "invalid_credentials", "client_ip": "192.0.2.5"})
	verifyEvent(t, logs, "job_access", map[string]any{"operation": "details", "username": "alice", "job_id": float64(42), "result": "not_visible"})
	verifyEvent(t, logs, "csrf_rejected", map[string]any{"reason": "origin_mismatch", "username": "alice"})
	verifyEvent(t, logs, "csrf_rejected", map[string]any{"reason": "missing_origin"})
	verifyEvent(t, logs, "api_rate_limited", map[string]any{"scope": "ip", "client_ip": "192.0.2.5"})
	verifyEvent(t, logs, "session_logout", map[string]any{"active": true, "username": "alice"})
}
