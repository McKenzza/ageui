package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPermissionOverrides(t *testing.T) {
	rules := permissionMatrix{
		jobsReadAll:    {deny: userMask, allow: managerMask | administratorMask},
		reportsReadOwn: {deny: operatorMask, allow: administratorMask},
	}
	a := application{allowClusterJobs: true}
	for _, tc := range []struct {
		grid                 string
		admin, jobs, reports bool
	}{
		{"user", false, false, true},
		{"operator", false, false, false},
		{"manager", false, true, true},
		{"user", true, true, true},
		{"operator", true, true, false},
		{"unknown", false, false, false},
	} {
		ac := a.gridAccess("alice", tc.grid)
		ac.rules = rules
		if tc.admin {
			ac = ac.withAppRoles([]string{"administrator"})
		}
		if ac.can(jobsReadAll) != tc.jobs || ac.can(reportsReadOwn) != tc.reports || !ac.can(historyReadAll) {
			t.Errorf("unexpected access for %+v", tc)
		}
		ac.clusterLists = false
		if ac.can(jobsReadAll) {
			t.Fatal("overrode global visibility")
		}
	}
}

func TestPermissionRoutes(t *testing.T) {
	a := application{permissions: &permissionCache{}, allowClusterJobs: true, origin: localOrigin, jobs: &jobCache{}}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	call := func(path string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	call("/api/jobs", 503)
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now().Add(-time.Minute)})
	call("/api/jobs", 503)
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{
		jobsReadOwn: {deny: userMask}, nodesRead: {deny: userMask}, queuesRead: {deny: userMask},
	}})
	for _, path := range []string{"/api/jobs/12", "/api/nodes/topology?name=node1", "/api/queues/hosts?queue=example"} {
		call(path, 403)
	}
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{
		historyReadOwn: {deny: userMask}, jobsReadAll: {deny: userMask}, reportsReadOwn: {deny: userMask},
	}})
	call("/api/jobs", 200)
	for _, path := range []string{"/api/jobs?scope=all", "/api/jobs/history", "/api/jobs/history/12", "/api/jobs/history/report", "/api/search?q=12"} {
		call(path, 403)
	}
}

func TestPermissionCachePostgres(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	cluster := fmt.Sprintf("permission-%d", time.Now().UnixNano())
	open := func(id string) *application {
		s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: id})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.db.Close() })
		if err := s.initAppRoles(ctx); err != nil {
			t.Fatal(err)
		}
		c := &permissionCache{store: s}
		if err := c.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		return &application{shares: s, permissions: c, allowClusterJobs: true}
	}
	a, b := open(cluster), open(cluster)
	db := a.shares.db
	defer db.ExecContext(ctx, "DELETE FROM ageui_role_permissions WHERE cluster_id=$1", cluster)
	defer db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1", cluster)
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, cluster); err != nil {
			t.Fatal(err)
		}
	}
	for p := range builtinPermissions {
		_, err := db.ExecContext(ctx, `INSERT INTO ageui_role_permissions(cluster_id,role,permission,allowed) VALUES ($1,'user',$2,true)`, cluster, p)
		if (err == nil) != configurable(p) {
			t.Fatalf("schema disagrees with catalog for %s: %v", p, err)
		}
	}
	exec("DELETE FROM ageui_role_permissions WHERE cluster_id=$1")
	exec(`INSERT INTO ageui_role_permissions(cluster_id,role,permission,allowed) VALUES
		($1,'user','jobs.manage.own',false),($1,'user','jobs.read.all',false),($1,'administrator','jobs.read.all',true)`)
	if ok, err := a.permitted(ctx, "alice", jobsManageOwn); !ok || err != nil {
		t.Fatal("expected previous snapshot", err)
	}
	if ok, err := a.checkPermission(ctx, "alice", jobsManageOwn, true); ok || err != nil {
		t.Fatal("fresh check missed revoke", err)
	}
	if ok, err := open(cluster+"-other").permitted(ctx, "alice", jobsReadAll); !ok || err != nil {
		t.Fatal("other cluster affected", err)
	}
	work, cancel := context.WithCancel(ctx)
	done := make(chan struct{}, 2)
	for _, app := range []*application{a, b} {
		go func() { app.permissions.watch(work, 10*time.Millisecond); done <- struct{}{} }()
	}
	defer func() { cancel(); <-done; <-done }()
	wait := func(want bool) {
		t.Helper()
		for _, app := range []*application{a, b} {
			deadline := time.Now().Add(4 * time.Second)
			for {
				got, err := app.permitted(ctx, "alice", jobsReadAll)
				if err != nil {
					t.Fatal(err)
				}
				if got == want {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("replica did not reach jobs.read.all=%v", want)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	wait(false)
	w := httptest.NewRecorder()
	b.serveProfile(w, httptest.NewRequest("GET", "/api/profile", nil), "alice", "ldap.test")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"allowClusterHistory":true`) || strings.Contains(w.Body.String(), `"allowClusterJobs":true`) {
		t.Fatal(w.Body.String())
	}
	exec(`INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by) VALUES ($1,'alice','administrator','test')`)
	wait(true)
	exec("DELETE FROM ageui_user_roles WHERE cluster_id=$1")
	wait(false)
	exec("DELETE FROM ageui_role_permissions WHERE cluster_id=$1")
	wait(true)
	b.shares.db.Close()
	deadline := time.Now().Add(3 * time.Second)
	for b.permissions.current.Load() != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ok, err := b.permitted(ctx, "alice", jobsReadAll); ok || err == nil {
		t.Fatal("failed refresh must invalidate grants")
	}
}

func TestPermissionCategoryUpgrade(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: "upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	// Shadow the real table for this connection only.
	s.db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TEMP TABLE ageui_role_permissions(cluster_id TEXT,role TEXT,permission TEXT CHECK(permission IN ('jobs.read.own')),allowed BOOLEAN)`,
		`INSERT INTO ageui_role_permissions VALUES ('upgrade','user','jobs.read.own',false)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.initAppRoles(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO ageui_role_permissions VALUES ('upgrade','administrator','notifications.infrastructure',true)`); err != nil {
		t.Fatal(err)
	}
	rules, err := s.readPermissions(ctx)
	if err != nil || rules[jobsReadOwn].deny != userMask || rules[notificationsInfrastructure].allow != administratorMask {
		t.Fatal(rules, err)
	}
}
