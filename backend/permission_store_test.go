package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ageui/internal/gridengine"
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

func permissionRequest(t *testing.T, a *application, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
	r.Header.Set("Origin", localOrigin)
	if method == "POST" && path == "/api/notifications" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	code := map[int]string{403: "forbidden", 503: "permissions_unavailable"}[want]
	var result struct{ Code string }
	if w.Code != want || code != "" && (json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Code != code) {
		t.Fatalf("%s %s: expected %d %s, got %d %s", method, path, want, code, w.Code, w.Body)
	}
	return w
}

func TestPermissionRoutes(t *testing.T) {
	a := application{permissions: &permissionCache{}, allowClusterJobs: true, origin: localOrigin, jobs: &jobCache{}}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	// Deny one grant at a time. A valid session and Origin ensure that a
	// different guard cannot mask an incorrectly wired route.
	routes := map[permission][]string{
		jobsReadOwn:      {"GET /api/jobs", "POST /api/jobs/refresh", "GET /api/jobs/42"},
		jobsReadAll:      {"GET /api/jobs?scope=all", "POST /api/jobs/refresh?scope=all"},
		jobsManageOwn:    {"POST /api/jobs/42/actions"},
		jobsWatchOwn:     {"GET /api/job-watches?id=42", "POST /api/job-watches?id=42"},
		jobsShareOwn:     {"GET /api/job-shares?id=42", "POST /api/job-shares", "DELETE /api/job-shares"},
		jobsResolveShare: {"POST /api/job-shares/resolve"},
		historyReadOwn:   {"GET /api/jobs/history", "GET /api/jobs/history/42", "GET /api/jobs/history/import", "GET /api/search?q=42"},
		historyReadAll:   {"GET /api/jobs/history?scope=all", "GET /api/jobs/history?scope=all&options=1", "GET /api/jobs/history?scope=all&pagination=count"},
		reportsReadOwn:   {"GET /api/jobs/history/report"},
		searchRead:       {"GET /api/search?q=42"},
		nodesRead:        {"GET /api/nodes", "GET /api/nodes/status", "GET /api/nodes/topology?name=node1"},
		queuesRead:       {"GET /api/queues", "GET /api/queues/usage", "GET /api/queues/hosts?queue=example"},
		eventsRead:       {"GET /api/events", "GET /api/events?view=search"},
		metricsRead:      {"GET /api/metrics/history", "POST /api/metrics/history"},
		notificationsOwn: {"GET /api/notifications", "GET /api/notifications?count=1", "POST /api/notifications"},
	}
	for grant, paths := range routes {
		t.Run(string(grant), func(t *testing.T) {
			for _, route := range paths {
				method, path, _ := strings.Cut(route, " ")
				a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{grant: {deny: userMask}}})
				permissionRequest(t, &a, method, path, "", 403)
				a.permissions.current.Store(&permissionSnapshot{checked: time.Now().Add(-time.Minute)})
				permissionRequest(t, &a, method, path, "", 503)
			}
		})
	}
}

func TestPermissionSessionRevocation(t *testing.T) {
	a := application{permissions: &permissionCache{}, origin: localOrigin, allowClusterJobs: true, jobs: &jobCache{byOwner: map[string][]job{
		"alice": {{ID: 1, Name: "mine"}}, "bob": {{ID: 2, Name: "other"}},
	}}}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	get := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return permissionRequest(t, &a, "GET", path, "", status)
	}
	get("/api/jobs", 503)
	get("/api/profile", 503)
	a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: permissionMatrix{
		jobsReadAll: {deny: userMask, allow: operatorMask}, historyReadAll: {deny: operatorMask},
	}})
	var previous string
	for _, operator := range []bool{true, false, true} {
		a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": operator}})
		var profile permissionSummary
		if err := json.Unmarshal(get("/api/profile", 200).Body.Bytes(), &profile); err != nil {
			t.Fatal(err)
		}
		own := get("/api/jobs?owner=bob", 200)
		if !strings.Contains(own.Body.String(), "mine") || strings.Contains(own.Body.String(), "other") {
			t.Fatal("own list leaked across owners")
		}
		revision := own.Header().Get("X-AgeUI-Permissions-Revision")
		if revision == "" || revision == previous || revision != profile.PermissionsRevision || profile.Permissions[jobsReadAll] != operator || profile.Permissions[historyReadAll] == operator {
			t.Fatal("inconsistent profile and jobs revision", profile)
		}
		previous = revision
		if operator {
			if !strings.Contains(get("/api/jobs?scope=all", 200).Body.String(), "other") {
				t.Fatal("missing cluster job")
			}
			get("/api/jobs/history?scope=all", 403)
		} else {
			get("/api/jobs?scope=all&role=operator&ageuiAdmin=true", 403)
		}
		get("/api/jobs/2?owner=bob", 404)
	}
}

func TestPermissionRevokeDuringLookup(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: fmt.Sprintf("revoke-%d", time.Now().UnixNano())})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if err := s.initAppRoles(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.db.Exec("DELETE FROM ageui_role_permissions WHERE cluster_id=$1", s.cluster)
	defer s.db.Exec("DELETE FROM ageui_job_shares WHERE cluster_id=$1", s.cluster)
	jobs := map[string][]job{"alice": {{ID: 42, Name: "simulation", Status: "pending", SubmissionTime: "1796510000", UserHold: new(bool)}}}
	a := application{shares: s, permissions: &permissionCache{store: s}, jobs: &jobCache{byOwner: jobs}, origin: localOrigin}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	if err := a.permissions.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	// Revoke on the primary inside the simulated scheduler lookup. The
	// replica snapshot stays unchanged until after both requests finish.
	revoke := func(p permission) {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ageui_role_permissions VALUES ($1,'user',$2,false)`, s.cluster, p); err != nil {
			t.Fatal(err)
		}
	}
	a.liveJobs = func(context.Context, string) (map[string][]job, error) { revoke(jobsManageOwn); return jobs, nil }
	a.changeJob = func(context.Context, string, int, string) error {
		t.Fatal("command executed after revocation")
		return nil
	}
	a.jobDetails = func(context.Context, int) ([]jobDetailField, error) {
		revoke(jobsShareOwn)
		return gridengine.ParseJobDetails("job_number: 42\nowner: alice\nsubmission_time: 1796510000\n"), nil
	}
	permissionRequest(t, &a, "POST", "/api/jobs/42/actions", `{"action":"hold","name":"simulation","submission_time":"1796510000"}`, 403)
	permissionRequest(t, &a, "POST", "/api/job-shares", `{"id":42,"submission_time":"1796510000"}`, 403)
	if _, err := s.status(ctx, jobShareKey{"alice", 42, 1796510000}, time.Now()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("expected no saved link", err)
	}
	for _, p := range []permission{jobsManageOwn, jobsShareOwn} {
		if ok, err := a.permitted(ctx, "alice", p); err != nil || !ok {
			t.Fatal("expected stale grant", p, err)
		}
		if ok, err := a.checkPermission(ctx, "alice", p, true); err != nil || ok {
			t.Fatal("expected revoked grant", p, err)
		}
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
		app := &application{shares: s, permissions: c, allowClusterJobs: true, jobs: &jobCache{}}
		app.sessions.start("token", "alice", time.Now().Add(time.Hour))
		return app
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
					status := http.StatusForbidden
					if want {
						status = http.StatusOK
					}
					permissionRequest(t, app, "GET", "/api/jobs?scope=all", "", status)
					permissionRequest(t, app, "GET", "/api/jobs", "", 200)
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
	w := permissionRequest(t, b, "GET", "/api/profile", "", 200)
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
	permissionRequest(t, b, "GET", "/api/jobs?scope=all", "", 503)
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

func TestPermissionInboxRevocation(t *testing.T) {
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/inbox.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	a := application{shares: s, permissions: &permissionCache{}, origin: localOrigin}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	a.roles.Store(&gridRoles{managers: map[string]bool{"alice": true}})
	// Keep the restricted record older than a visible one so "through"
	// spans both records. Restoring access must reveal it still unread.
	for _, category := range []string{"manager", "admin", "data"} {
		if err := s.addInbox(t.Context(), "alice", inboxItem{Category: category, Severity: "warning", Kind: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string) inboxPage {
		t.Helper()
		var page inboxPage
		w := permissionRequest(t, &a, "GET", "/api/notifications"+query, "", 200)
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	reset := func(rules permissionMatrix) {
		a.permissions.current.Store(&permissionSnapshot{checked: time.Now(), rules: rules})
	}
	reset(nil)
	before := get("?category=manager")
	if len(before.Items) != 1 || before.Unread != 3 {
		t.Fatal(before)
	}
	reset(permissionMatrix{notificationsCertificates: {deny: managerMask}, notificationsInfrastructure: {deny: managerMask}})
	if p := get("?category=manager&role=manager"); len(p.Items) != 0 || p.Unread != 1 {
		t.Fatal(p)
	}
	if p := get("?count=1"); p.Unread != 1 || p.Latest != before.Latest {
		t.Fatal(p)
	}
	if p := get(""); len(p.Items) != 1 || p.Items[0].Category != "data" {
		t.Fatal(p)
	}
	for _, body := range []string{fmt.Sprintf("id=%d", before.Items[0].ID), fmt.Sprintf("through=%d", before.Latest)} {
		permissionRequest(t, &a, "POST", "/api/notifications", body, 204)
	}
	reset(nil)
	if p := get("?state=unread"); p.Unread != 2 || len(p.Items) != 2 || p.Items[0].Category != "admin" || p.Items[1].Category != "manager" {
		t.Fatal(p)
	}
}
