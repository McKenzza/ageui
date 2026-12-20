package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProviderStatus(t *testing.T) {
	a := &application{}
	a.providers.ldap = func(context.Context) error { t.Fatal("HTTP must only read the cache"); return nil }
	check := func(status string) {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/api/auth/status", nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `"status":"`+status+`"`) || strings.Contains(body, "oidc") || strings.Contains(body, "private") {
			t.Fatal(w.Code, body)
		}
	}
	check("checking")
	ctx := context.Background()
	now := time.Now()
	for i, step := range []struct {
		elapsed time.Duration
		err     error
		status  string
	}{
		{time.Millisecond, nil, "available"},
		{time.Second, nil, "slow"},
		{5 * time.Second, errors.New("private host"), "unavailable"},
		{5 * time.Second, errors.New("private host"), "unavailable"},
		{time.Millisecond, nil, "available"},
	} {
		a.recordProvider(ctx, "ldap", now.Add(time.Duration(i)*time.Millisecond), step.elapsed, step.err)
		check(step.status)
	}
	events := a.events.recent
	if len(events) != 3 || events[0].Kind != "auth_slow" || events[1].Kind != "auth_failed" || events[2].Kind != "auth_recovered" {
		t.Fatal(events)
	}
	var follower providerHealth
	follower.ldap = a.providers.ldap
	follower.install(a.providers.snapshot())
	if follower.status(now)["ldap"].Status != "available" || follower.status(now.Add(3 * time.Minute))["ldap"].Status != "stale" {
		t.Fatal(follower.snapshot())
	}
}
