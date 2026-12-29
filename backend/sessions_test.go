package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionTTLConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		args      []string
		want      time.Duration
	}{
		{name: "default", want: 24 * time.Hour},
		{name: "env", env: "8h30m", want: 8*time.Hour + 30*time.Minute},
		{name: "flag overrides env", env: "invalid", args: []string{"--session-ttl=2h"}, want: 2 * time.Hour},
		{name: "invalid env", env: "three days"},
		{name: "zero env", env: "0s"},
		{name: "negative flag", args: []string{"--session-ttl=-1h"}},
		{name: "subsecond flag", args: []string{"--session-ttl=500ms"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGEUI_SESSION_TTL", tc.env)
			cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), tc.args)
			if tc.want == 0 {
				if err == nil {
					t.Fatal("invalid duration was accepted")
				}
			} else if err != nil || cfg.sessionTTL != tc.want {
				t.Fatalf("got TTL %v (%v), want %v", cfg.sessionTTL, err, tc.want)
			}
		})
	}
}

func TestSessionDeadlineAppliesToCookieAndProtectedEndpoints(t *testing.T) {
	app := &application{
		origin: localOrigin, sessionTTL: 2 * time.Hour, queues: []string{"compute.q"},
		jobs:         &jobCache{},
		authenticate: func(username, password string, groups memberships) (bool, string, error) { return true, "", nil },
	}
	login := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader("username=alice&password=test"))
	login.Header.Set("Origin", localOrigin)
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, login)
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusNoContent || len(cookies) != 1 {
		t.Fatalf("unexpected login response: %d %#v", rec.Code, cookies)
	}
	cookie := cookies[0]
	stored, ok := app.sessions.entries.Load(cookie.Value)
	if !ok {
		t.Fatal("login did not create a server session")
	}
	entry := stored.(session)
	if cookie.MaxAge != 7200 || !cookie.Expires.Equal(entry.expiresAt.Truncate(time.Second)) {
		t.Fatalf("cookie deadline %+v differs from server deadline %v", cookie, entry.expiresAt)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("listing jobs unexpectedly failed or renewed the cookie: %d %v", rec.Code, rec.Header())
	}
	if current, _ := app.sessions.entries.Load(cookie.Value); current != entry {
		t.Fatal("listing jobs renewed the server session")
	}

	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, "/api/jobs"},
		{http.MethodGet, "/api/jobs/42"},
		{http.MethodPost, "/api/jobs/refresh"},
		{http.MethodGet, "/api/jobs/history"},
		{http.MethodGet, "/api/jobs/history/42?submission_time=0"},
		{http.MethodGet, "/api/queues"},
	} {
		app.sessions.start(cookie.Value, entry.username, time.Now().Add(-time.Second))
		req := httptest.NewRequest(endpoint.method, endpoint.path, nil)
		req.Header.Set("Origin", localOrigin)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s accepted an expired session: %d", endpoint.method, endpoint.path, rec.Code)
		}
		if _, ok := app.sessions.entries.Load(cookie.Value); ok {
			t.Errorf("%s did not discard the expired session", endpoint.path)
		}
	}
}

func TestSessionCleanupRemovesOnlyExpiredEntries(t *testing.T) {
	var store sessionStore
	now := time.Now()
	store.start("expired", "alice", now)
	store.start("active", "bob", now.Add(time.Hour))
	store.purgeExpired(now)

	if _, exists := store.entries.Load("expired"); exists {
		t.Error("expired session still stored")
	}
	if owner, ok := store.owner("active"); !ok || owner != "bob" {
		t.Error("cleanup removed a valid session")
	}
}

func TestRememberMeControlsCookiePersistence(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		persistent   bool
		status       int
	}{
		{"persistent", "&remember_me=true", true, http.StatusNoContent},
		{"browser session", "&remember_me=false", false, http.StatusNoContent},
		{"invalid value", "&remember_me=other", false, http.StatusBadRequest},
		{"duplicate value", "&remember_me=true&remember_me=false", false, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &application{
				origin: localOrigin, sessionTTL: 2 * time.Hour, secure: true,
				authenticate: func(username, password string, groups memberships) (bool, string, error) { return true, "", nil },
			}
			req := httptest.NewRequest(http.MethodPost, "/api/login",
				strings.NewReader("username=alice&password=test"+tc.fields))
			req.Header.Set("Origin", localOrigin)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			cookies := rec.Result().Cookies()
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.status != http.StatusNoContent {
				if len(cookies) != 0 {
					t.Fatal("invalid form issued a cookie")
				}
				return
			}
			if len(cookies) != 1 {
				t.Fatalf("issued %d cookies, want 1", len(cookies))
			}
			cookie := cookies[0]
			stored, ok := app.sessions.entries.Load(cookie.Value)
			if !ok || !stored.(session).expiresAt.After(time.Now()) || !cookie.HttpOnly || !cookie.Secure {
				t.Fatal("login did not issue a protected, expiring session")
			}
			if tc.persistent {
				if cookie.MaxAge != 7200 || !cookie.Expires.Equal(stored.(session).expiresAt.Truncate(time.Second)) {
					t.Fatalf("unexpected persistent cookie: %v", cookie)
				}
			} else if cookie.MaxAge != 0 || !cookie.Expires.IsZero() {
				t.Fatalf("browser session cookie has a persistent expiry: %v", cookie)
			}
		})
	}
}

func TestSessionRotationAndLogout(t *testing.T) {
	const origin = "https://ageui.example.org"
	app := &application{origin: origin, secure: true, sessionTTL: time.Hour, authenticate: func(string, string, memberships) (bool, string, error) { return true, "", nil }}
	request := func(method, path, source string, cookie *http.Cookie, status int) []*http.Cookie {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader("username=alice&password=test"))
		r.Header.Set("Origin", source)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, r)
		resp := rec.Result()
		defer resp.Body.Close()
		if resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status %d, cache policy %q", path, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
		return resp.Cookies()
	}
	sessionCookie := func(cookies []*http.Cookie) *http.Cookie {
		t.Helper()
		if len(cookies) != 1 {
			t.Fatalf("expected one cookie, got %d", len(cookies))
		}
		c := cookies[0]
		if c.Name != cookieName || c.Path != "/" || c.Domain != "" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			t.Fatal("unexpected session cookie attributes")
		}
		return c
	}
	first := sessionCookie(request("POST", "/api/login", origin, nil, 204))
	current := sessionCookie(request("POST", "/api/login", origin, first, 204))
	if current.Value == "" || current.Value == first.Value {
		t.Fatal("session was not rotated")
	}
	request("GET", "/api/jobs", origin, first, 401)
	if len(request("POST", "/api/logout", "https://other.example.org", current, 403)) != 0 {
		t.Fatal("rejected logout modified cookie")
	}
	if _, ok := app.sessions.owner(current.Value); !ok {
		t.Fatal("rejected logout invalidated session")
	}
	expired := sessionCookie(request("POST", "/api/logout", origin, current, 204))
	if expired.Value != "" || expired.MaxAge >= 0 || expired.Expires.IsZero() || !expired.Expires.Before(time.Now()) {
		t.Fatal("logout did not expire cookie")
	}
	request("GET", "/api/jobs", origin, current, 401)
}
