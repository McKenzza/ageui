package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminActionsGridRoleFlags(t *testing.T) {
	t.Setenv("AGEUI_ADMIN_ACTIONS", "false")
	t.Setenv("AGEUI_DB_DRIVER", "none")
	t.Setenv("AGEUI_DB_POSTGRES_DSN", "host=localhost dbname=test")
	t.Setenv("AGEUI_DB_POSTGRES_DSN_FILE", "")
	for _, tc := range []struct {
		env, args        string
		enabled, invalid bool
	}{
		{"", "", false, false}, {"true", "--admin-actions", false, true}, {"true", "--db-driver=postgres", false, true},
		{"true", "--admin-actions --db-driver=postgres", true, false}, {"invalid", "", false, true},
		{"invalid", "--admin-grid-role-actions=false", false, false}, {"false", "--admin-actions --db-driver=postgres --admin-grid-role-actions", true, false},
	} {
		t.Setenv("AGEUI_ADMIN_GRID_ROLE_ACTIONS", tc.env)
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), strings.Fields(tc.args))
		if (err != nil) != tc.invalid || err == nil && cfg.adminGridRoleActions != tc.enabled {
			t.Fatal(tc, err)
		}
	}
}

func TestAdminActionsGridRoles(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	cluster := fmt.Sprintf("roles-%d", time.Now().UnixNano())
	s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: cluster})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if err = s.initAudit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.initAppRoles(ctx); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("qconf", `#!/bin/sh
cd "$FIXTURE" || exit 1
case "$1" in
 -sm) cat managers; exit $?;;
 -so) cat operators; exit $?;;
esac
[ "$#" = 2 ] || exit 1
echo "$1 $2" >> calls
[ ! -f noop ] || exit 0
case "$1" in
 -am) echo "$2" >> managers;;
 -ao) echo "$2" >> operators;;
 -dm) grep -Fxv "$2" managers > tmp; mv tmp managers;;
 -do) grep -Fxv "$2" operators > tmp; mv tmp operators;;
 *) exit 1;;
esac
[ ! -f fail ]
`)
	write("managers", "alice\nother\n")
	write("operators", "bob\n")
	g := &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"FIXTURE=" + dir, "PATH=/usr/bin:/bin"}}
	a := &application{origin: localOrigin, clusterID: cluster, shares: s, auditDays: 90, admin: &adminActions{engine: g}, adminUsers: map[string]bool{"alice": true, "bob": true}}
	a.roles.Store(g.currentMembers(ctx))
	for _, name := range []string{"alice", "bob", "other"} {
		a.sessions.start("ldap."+name, name, time.Now().Add(time.Hour))
	}
	post := func(actor, body, ticket string, want int) string {
		t.Helper()
		path := adminPreviewPath
		if ticket != "" {
			path = adminConfirmPath
			body += "&confirmation=" + url.QueryEscape(ticket)
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", localOrigin)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "ldap." + actor})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d %s", actor, body, w.Code, want, w.Body)
		}
		if want != 200 {
			return ""
		}
		var plan struct {
			gridRolePlan
			Confirmation string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || plan.Confirmation == "" || plan.Before == plan.After || plan.User != "carol" {
			t.Fatal(plan, err)
		}
		return plan.Confirmation
	}
	const add = "action=add-manager&user=carol"
	post("alice", add, "", 403)
	a.admin.gridRoleChanges = true
	post("bob", add, "", 403)
	post("other", add, "", 403)
	post("alice", "action=remove-manager&user=alice", "", 403)
	post("alice", "action=remove-manager&user=root", "", 403)
	for _, arg := range []string{"-sm", "carol,bob", "carol&user=bob", "carol&batch=1", "carol%0A"} {
		post("alice", "action=add-operator&user="+arg, "", 400)
	}
	ticket := post("alice", add, "", 200)
	post("alice", "action=add-operator&user=carol", ticket, 409)
	post("alice", add, ticket, 409)
	ticket = post("alice", add, "", 200)
	write("operators", "bob\ncarol\n")
	post("alice", add, ticket, 409)
	write("operators", "unexpected output")
	post("alice", add, "", 503)
	write("operators", "bob\n")
	ticket = post("alice", add, "", 200)
	write("managers", "other\n")
	post("alice", add, ticket, 403)
	write("managers", "alice\nother\n")
	for _, action := range []string{"add-manager", "add-operator", "remove-manager", "remove-operator"} {
		body := "action=" + action + "&user=carol"
		ticket = post("alice", body, "", 200)
		post("alice", body, ticket, 204)
		post("alice", body, ticket, 409)
		post("alice", body, "", 409)
		if action == "remove-manager" && a.roles.Load().role("carol") != "operator" {
			t.Fatal("lost remaining operator membership")
		}
	}
	write("noop", "")
	post("alice", add, post("alice", add, "", 200), 502)
	if err := os.Rename(filepath.Join(dir, "noop"), filepath.Join(dir, "fail")); err != nil {
		t.Fatal(err)
	}
	post("alice", add, post("alice", add, "", 200), 502)
	if a.roles.Load().role("carol") != "manager" {
		t.Fatal("missing failed command read-back")
	}
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || string(data) != "-am carol\n-ao carol\n-dm carol\n-do carol\n-am carol\n-am carol\n" {
		t.Fatal(string(data), err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND target='carol' AND action LIKE '%.confirm' AND result='success' AND prior<>subsequent`, cluster).Scan(&count); err != nil || count != 4 {
		t.Fatal(count, err)
	}
}
