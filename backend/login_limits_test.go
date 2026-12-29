package main

import (
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoginLimitConfig(t *testing.T) {
	parse := func(args ...string) (loginConfig, error) {
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		return cfg.login, err
	}
	t.Setenv("AGEUI_LOGIN_ATTEMPTS_PER_IP", "12")
	t.Setenv("AGEUI_LOGIN_FAILURES_PER_USER", "3")
	t.Setenv("AGEUI_LDAP_MAX_CONCURRENT", "bad")
	t.Setenv("AGEUI_LOGIN_TRUSTED_PROXIES", "192.0.2.1, ::1")
	if _, err := parse(); err == nil {
		t.Fatal("invalid environment accepted")
	}
	cfg, err := parse("--ldap-max-concurrent=4")
	if err != nil || cfg.parallel != 4 || cfg.perIP != 12 || cfg.failures != 3 || len(cfg.proxies) != 2 {
		t.Fatal(cfg, err)
	}
	t.Setenv("AGEUI_LDAP_MAX_CONCURRENT", "20")
	for _, arg := range []string{"--ldap-max-concurrent=-1", "--login-attempts-per-ip=0", "--login-failures-per-user=0", "--login-trusted-proxies=not-an-ip"} {
		if _, err := parse(arg); err == nil {
			t.Fatal("accepted", arg)
		}
	}
	cfg, err = parse("--login-trusted-proxies=")
	if err != nil || len(cfg.proxies) != 0 {
		t.Fatal(cfg, err)
	}
}

func loginAttempt(app *application, peer, forwarded, user string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(url.Values{"username": {user}, "password": {"test"}}.Encode()))
	r.RemoteAddr = peer
	r.Header.Set("Origin", app.origin)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if forwarded != "" {
		r.Header.Set("X-Forwarded-For", forwarded)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	return w
}

func TestLoginLimits(t *testing.T) {
	const local = "127.0.0.1:8080"
	cfg := defaultLoginConfig()
	cfg.failures = 2
	cfg.perIP = 3
	calls := 0
	app := &application{origin: localOrigin, sessionTTL: time.Hour, logins: loginLimiter{config: cfg},
		authenticate: func(user, password string, groups memberships) (bool, string, error) {
			calls++
			if user == "offline" {
				return false, "", errors.New("directory offline")
			}
			return user == "valid", "", nil
		}}
	check := func(peer, ip, user string, status int) {
		t.Helper()
		before := calls
		w := loginAttempt(app, peer, ip, user)
		if w.Code != status {
			t.Fatalf("%s: %d %s", user, w.Code, w.Body.String())
		}
		if status == 429 {
			wait, err := strconv.Atoi(w.Header().Get("Retry-After"))
			if err != nil || wait < 1 || wait > 60 || calls != before || !strings.Contains(w.Body.String(), "login_rate_limited") || len(w.Result().Cookies()) != 0 {
				t.Fatalf("invalid throttle response: %v %s", w.Header(), w.Body.String())
			}
		}
	}
	check(local, "192.0.2.1", "Alice", 401)
	check(local, "192.0.2.2", "alice", 401)
	check(local, "192.0.2.3", " ALICE ", 429)
	check(local, "192.0.2.3", "valid", 204)
	check(local, "192.0.2.3", "valid", 204)
	check(local, "192.0.2.3", "valid", 204)
	check(local, "::ffff:192.0.2.3", "other", 429)
	for i := range 3 {
		check("192.0.2.4:80", "192.0.2."+strconv.Itoa(i), "offline", 503)
	}
	check("192.0.2.4:81", "192.0.2.7", "valid", 429)
	check(local, "192.0.2.5", "offline", 503)
}

func TestLDAPConcurrency(t *testing.T) {
	cfg := defaultLoginConfig()
	cfg.parallel = 2
	cfg.failures = 1
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	app := &application{origin: localOrigin, sessionTTL: time.Hour, logins: loginLimiter{config: cfg},
		authenticate: func(user, password string, groups memberships) (bool, string, error) {
			if user == "one" || user == "two" {
				started <- struct{}{}
				<-release
			}
			return true, "", nil
		}}
	done := make(chan int, 2)
	attempt := func(name string) int { return loginAttempt(app, "192.0.2.20:1234", "", name).Code }
	for _, name := range []string{"one", "two"} {
		go func() { done <- attempt(name) }()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("LDAP not started")
		}
		if name == "one" && attempt("ONE") != 429 {
			close(release)
			t.Fatal("concurrent user limit not enforced")
		}
	}
	if attempt("three") != 429 {
		t.Error("allowed excess concurrent request")
	}
	close(release)
	if <-done != 204 || <-done != 204 || attempt("three") != 204 {
		t.Fatal("LDAP capacity not released")
	}
}

func TestLoginWindowExpiry(t *testing.T) {
	now := time.Unix(100, 0)
	l := loginLimiter{config: loginConfig{perIP: 1, failures: 1, parallel: 2}}
	r := httptest.NewRequest("POST", "/api/login", nil)
	user := [32]byte{1}
	if delay, _ := l.begin(r, user, now); delay != 0 {
		t.Fatal("first attempt blocked")
	}
	l.finish(user, true, now.Add(time.Second))
	if delay, _ := l.begin(r, user, now.Add(time.Minute)); delay != time.Second {
		t.Fatal(delay)
	}
	if delay, _ := l.begin(r, user, now.Add(time.Minute+time.Second)); delay != 0 {
		t.Fatal(delay)
	}
	l.finish(user, false, now.Add(time.Minute+time.Second))
	r.RemoteAddr = "192.0.2.2:2345"
	l.begin(r, user, now.Add(3*time.Minute))
	if len(l.ips) != 1 || l.ips[netip.MustParseAddr("192.0.2.2")].count != 1 {
		t.Fatal(l.ips)
	}
}
