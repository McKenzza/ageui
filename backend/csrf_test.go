package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCSRFOriginRequired(t *testing.T) {
	const origin = "https://ageui.example.org"
	app := &application{origin: origin}
	app.sessions.start("test-session", "alice", time.Now().Add(time.Hour))
	for _, route := range []string{
		"POST /api/login", "POST /api/logout", "POST /api/jobs/refresh",
		"POST /api/jobs/42/actions", "POST /api/metrics/history",
		"POST /api/job-shares", "DELETE /api/job-shares", "POST /api/job-shares/resolve",
	} {
		method, path, _ := strings.Cut(route, " ")
		t.Run(route, func(t *testing.T) {
			for _, origins := range [][]string{nil, {""}, {"null"}, {"https://other.example.org"}, {"http://ageui.example.org"}, {origin + ":8443"}, {origin, origin}, {origin, "https://other.example.org"}} {
				r := httptest.NewRequest(method, path, nil)
				r.AddCookie(&http.Cookie{Name: cookieName, Value: "test-session"})
				for _, value := range origins {
					r.Header.Add("Origin", value)
				}
				w := httptest.NewRecorder()
				app.ServeHTTP(w, r)
				if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
					t.Fatalf("Origin %q: expected 403 without cookies, got %d", origins, w.Code)
				}
				if _, ok := app.sessions.owner("test-session"); !ok {
					t.Fatal("rejected request invalidated the session")
				}
			}
		})
	}
}
