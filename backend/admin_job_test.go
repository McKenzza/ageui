package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminActionsJobFlags(t *testing.T) {
	t.Setenv("AGEUI_ADMIN_JOB_ACTIONS", "true")
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	if _, err := parse("--admin-actions", "--jobs-visibility=own"); err == nil {
		t.Fatal("enabled in private mode")
	}
	if _, err := parse("--admin-actions=false", "--jobs-visibility=all"); err == nil {
		t.Fatal("enabled without admin actions")
	}
	if cfg, err := parse("--admin-actions", "--jobs-visibility=all"); err != nil || !cfg.adminJobActions {
		t.Fatal(err)
	}
	t.Setenv("AGEUI_ADMIN_JOB_ACTIONS", "bad")
	if _, err := parse(); err == nil {
		t.Fatal("bad env")
	}
	if cfg, err := parse("--admin-job-actions=false"); err != nil || cfg.adminJobActions {
		t.Fatal(err)
	}
}

func TestAdminActionsJobHolds(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("qconf", `#!/bin/sh
case "$1" in
 -sm) echo manager;;
 -so) cat "$FIXTURE/operator";;
 *) exit 1;;
esac`)
	write("operator", "alice")
	g := &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"FIXTURE=" + dir, "PATH=/bin:/usr/bin"}}
	j := job{ID: 42, Name: "test", Status: "pending", SubmissionTime: "2026-12-10T12:00:00"}
	calls := ""
	a := application{origin: localOrigin, allowClusterJobs: true, admin: &adminActions{engine: g}, jobs: &jobCache{}, liveJobs: func(ctx context.Context, user string) (map[string][]job, error) {
		if user != "bob" {
			t.Fatal(user)
		}
		return map[string][]job{"bob": {j}}, nil
	}, changeJob: func(ctx context.Context, action string, id int) error {
		if id != 42 {
			t.Fatal(id)
		}
		calls += action + " "
		return nil
	}}
	a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": true}})
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	request := func(path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", localOrigin)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d %s", path, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	hold := "action=hold-job&id=42&name=test&owner=bob&submission_time=" + url.QueryEscape(j.SubmissionTime)
	release := strings.Replace(hold, "hold-job", "release-job", 1)
	preview := func(body string) string {
		t.Helper()
		var plan struct{ Confirmation, Owner string }
		if json.Unmarshal([]byte(request(adminPreviewPath, body, 200)), &plan) != nil || plan.Owner != "bob" || plan.Confirmation == "" {
			t.Fatal(plan)
		}
		return body + "&confirmation=" + url.QueryEscape(plan.Confirmation)
	}
	request(adminPreviewPath, hold, 403)
	g.operatorHolds = true
	if !a.sessionAccess("alice").can(jobsManageAll) || a.sessionAccess("bob").can(jobsManageAll) {
		t.Fatal("role gates")
	}
	a.allowClusterJobs = false
	request(adminPreviewPath, hold, 403)
	a.allowClusterJobs = true
	ac := a.sessionAccess("alice")
	ac.rules = permissionMatrix{jobsReadAll: {deny: operatorMask}}
	if ac.can(jobsManageAll) {
		t.Fatal("management without cluster visibility")
	}
	request(adminPreviewPath, hold+"&id=43", 400)
	request(adminPreviewPath, strings.Replace(hold, "bob", "alice", 1), 400)
	request(adminPreviewPath, release, 409)
	j.Tasks = "1-9"
	request(adminPreviewPath, hold, 409)
	j.Tasks = ""
	ticket := preview(hold)
	a.jobActions.Store(42, struct{}{})
	request(adminConfirmPath, ticket, 409)
	a.jobActions.Delete(42)
	j.SubmissionTime += "0"
	request(adminConfirmPath, ticket, 409)
	j.SubmissionTime = strings.TrimSuffix(j.SubmissionTime, "0")
	ticket = preview(hold)
	write("operator", "other")
	request(adminConfirmPath, ticket, 403)
	write("operator", "alice")
	ticket = preview(hold)
	request(adminConfirmPath, ticket, 204)
	request(adminConfirmPath, ticket, 409)
	j.Status = "held"
	request(adminPreviewPath, release, 409)
	j.OperatorHold = new(bool)
	request(adminPreviewPath, release, 409)
	*j.OperatorHold = true
	request(adminConfirmPath, preview(release), 204)
	if calls != "hold-job release-job " {
		t.Fatal(calls)
	}
}

func TestAdminActionsJobList(t *testing.T) {
	held := true
	cache := jobCache{byOwner: map[string][]job{"bob": {{ID: 42, OperatorHold: &held, UserHold: &held}}}}
	own, _, _, _ := cache.list("bob", false, false)
	if own.([]job)[0].OperatorHold != nil {
		t.Fatal("unexpected operator metadata")
	}
	for _, admin := range []bool{false, true} {
		all, _, _, _ := cache.list("alice", true, admin)
		row := all.([]clusterJob)[0]
		if row.UserHold != nil || (row.OperatorHold != nil) != admin {
			t.Fatal(row)
		}
	}
}
