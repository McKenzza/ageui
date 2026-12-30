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

	"ageui/internal/gridengine"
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

func TestAdminActionsJobs(t *testing.T) {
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
	var siblings []job
	calls := ""
	a := application{origin: localOrigin, allowClusterJobs: true, admin: &adminActions{engine: g}, jobs: &jobCache{}, liveJobs: func(ctx context.Context, user string) (map[string][]job, error) {
		if user != "bob" {
			t.Fatal(user)
		}
		return map[string][]job{"bob": append([]job{j}, siblings...)}, nil
	}, changeJob: func(ctx context.Context, action string, id int, tasks string) error {
		if id != 42 {
			t.Fatal(id)
		}
		calls += action + tasks + " "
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
	g.adminJobActions = true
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
	request(adminPreviewPath, hold+"&tasks=1,43", 400)
	request(adminPreviewPath, hold+"&tasks=10", 409)
	array := hold + "&tasks=1-9:2"
	request(adminConfirmPath, strings.Replace(preview(array), "tasks=1-9:2", "tasks=all", 1), 409)
	request(adminConfirmPath, preview(array), 204)
	if calls != "hold-job1-9:2 " {
		t.Fatal(calls)
	}
	calls = ""
	j.Tasks = ""
	read := strings.Replace(hold, "hold-job", "job-priority", 1)
	set := strings.Replace(hold, "hold-job", "set-job-priority", 1) + "&before=0&after=-12"
	write("qstat", `#!/bin/sh
[ "$*" = "-xml -j 42" ] || exit 1
cat "$FIXTURE/detail"`)
	write("qalter", `#!/bin/sh
echo "$*" >> "$FIXTURE/changes"`)
	detail := `<detailed_job_info><djob_info><element><JB_job_number>42</JB_job_number><JB_job_name>test</JB_job_name><JB_owner>bob</JB_owner><JB_submission_time>2026-12-10T12:00:00</JB_submission_time><JB_priority>1024</JB_priority><JB_cwd>secret</JB_cwd><JAT_prio>0.42</JAT_prio></element></djob_info></detailed_job_info>`
	write("detail", detail)
	a.allowClusterJobs = false
	request(adminPreviewPath, read, 403)
	a.allowClusterJobs = true
	if got := strings.TrimSpace(request(adminPreviewPath, read, 200)); got != `{"priority":0}` {
		t.Fatal(got)
	}
	request(adminPreviewPath, strings.Replace(set, "after=-12", "after=1025", 1), 400)
	request(adminPreviewPath, strings.Replace(set, "after=-12", "after=0", 1), 400)
	j.Tasks = "1-9"
	request(adminPreviewPath, read, 409)
	j.Tasks = ""
	j.Status = "running"
	request(adminPreviewPath, set, 409)
	j.Status = "held"
	request(adminPreviewPath, read, 200)
	j.Status = "pending"
	request(adminConfirmPath, strings.Replace(preview(set), "after=-12", "after=12", 1), 409)
	stale := preview(set)
	write("detail", strings.Replace(detail, "1024", "1025", 1))
	request(adminConfirmPath, stale, 409)
	write("detail", strings.Replace(detail, "bob", "eve", 1))
	request(adminPreviewPath, read, 502)
	write("detail", detail)
	change := preview(set)
	request(adminConfirmPath, change, 204)
	request(adminConfirmPath, change, 409)
	if got, err := os.ReadFile(filepath.Join(dir, "changes")); err != nil || string(got) != "-p -12 42\n" {
		t.Fatal(string(got), err)
	}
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

	queue, node := "compute.q", "n1.example.org"
	started := "2026-12-10T12:05:00"
	j = job{ID: 42, Name: "test", Status: "running", StartTime: started, StartedAt: gridengine.StartTime(started), Queue: &queue, Node: &node, ExecutionAction: "suspend-job"}
	suspend := "action=suspend-job&id=42&name=test&owner=bob&start_time=" + url.QueryEscape(started)
	resume := strings.Replace(suspend, "suspend-job", "resume-job", 1)
	request(adminPreviewPath, strings.Replace(suspend, "start_time", "submission_time", 1), 400)
	request(adminPreviewPath, resume, 409)
	request(adminPreviewPath, hold, 409)
	request(adminPreviewPath, suspend+"&node=n1", 400)
	j.Tasks = "2"
	request(adminPreviewPath, suspend, 409)
	sibling := j
	sibling.Tasks = "3"
	sibling.StartTime = "2026-12-10T12:06:00"
	siblings = []job{sibling}
	group := suspend + "&tasks=2-3&source_tasks=2"
	request(adminPreviewPath, suspend+"&tasks=2-3&source_tasks=3", 409)
	request(adminPreviewPath, suspend+"&tasks=2&source_tasks=3", 409)
	confirmed := preview(group)
	siblings[0].StartTime = "2026-12-10T12:07:00"
	request(adminConfirmPath, confirmed, 409)
	request(adminConfirmPath, preview(group), 204)
	request(adminConfirmPath, preview(suspend+"&tasks=all"), 204)
	if calls != "hold-job release-job suspend-job2-3 suspend-joball " {
		t.Fatal(calls)
	}
	calls = "hold-job release-job "
	siblings = nil
	j.Tasks = ""
	j.Deleting = true
	request(adminPreviewPath, suspend, 409)
	j.Deleting = false
	ticket = preview(suspend)
	node = "n2.example.org"
	request(adminConfirmPath, ticket, 409)
	ticket = preview(suspend)
	j.StartTime = "2026-12-10T12:06:00"
	request(adminConfirmPath, ticket, 409)
	j.StartTime = started
	ticket = preview(suspend)
	write("operator", "other")
	request(adminConfirmPath, ticket, 403)
	write("operator", "alice")
	ticket = preview(suspend)
	request(adminConfirmPath, ticket, 204)
	request(adminConfirmPath, ticket, 409)
	j.Status = "suspended"
	j.ExecutionAction = ""
	request(adminPreviewPath, resume, 409)
	j.ExecutionAction = "resume-job"
	ticket = preview(resume)
	j.ExecutionAction = ""
	request(adminConfirmPath, ticket, 409)
	j.ExecutionAction = "resume-job"
	request(adminConfirmPath, preview(resume), 204)
	reschedule := strings.Replace(suspend, "suspend-job", "reschedule-job", 1)
	request(adminPreviewPath, reschedule, 409)
	j.Status = "running"
	j.ExecutionAction = ""
	request(adminPreviewPath, reschedule, 409)
	j.ExecutionAction = "suspend-job"
	request(adminConfirmPath, strings.Replace(preview(suspend), "suspend-job", "reschedule-job", 1), 409)
	ticket = preview(reschedule)
	node = "n3.example.org"
	request(adminConfirmPath, ticket, 409)
	ticket = preview(reschedule)
	request(adminConfirmPath, ticket, 204)
	request(adminConfirmPath, ticket, 409)
	if calls != "hold-job release-job suspend-job resume-job reschedule-job " {
		t.Fatal(calls)
	}
	calls = ""
	cancel := strings.Replace(suspend, "suspend-job", "cancel-job", 1)
	request(adminPreviewPath, cancel, 400)
	for _, reason := range []string{"  ", "x\ny", strings.Repeat("я", 257)} {
		request(adminPreviewPath, cancel+"&reason="+url.QueryEscape(reason), 400)
	}
	cancel += "&reason=maintenance"
	request(adminPreviewPath, cancel, 503)
	store, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: dir + "/jobs.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	a.shares = store
	if err := store.initAudit(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.auditDays = 1
	j.Tasks = "1-2"
	request(adminPreviewPath, cancel, 409)
	request(adminConfirmPath, preview(cancel+"&tasks=2"), 204)
	arrayPage, err := store.inbox(t.Context(), "bob", "jobs", "", "", 0, false)
	if err != nil || len(arrayPage.Items) != 1 || !strings.Contains(string(arrayPage.Items[0].Details), `"tasks":"2"`) || calls != "cancel-job2 " {
		t.Fatal(arrayPage, err, calls)
	}
	calls = ""
	j.Tasks = ""
	request(adminConfirmPath, strings.Replace(preview(cancel), "maintenance", "changed", 1), 409)
	ticket = preview(cancel)
	node = "another"
	request(adminConfirmPath, ticket, 409)
	ticket = preview(cancel)
	write("operator", "other")
	request(adminConfirmPath, ticket, 403)
	write("operator", "alice")
	ticket = preview(cancel)
	request(adminConfirmPath, ticket, 204)
	request(adminConfirmPath, ticket, 409)
	if calls != "cancel-job " {
		t.Fatal(calls)
	}
	var recorded string
	if err := store.db.QueryRow("SELECT reason FROM ageui_audit WHERE action='cancel-job.confirm' AND result='success' AND username='alice' AND target='42'").Scan(&recorded); err != nil || recorded != "maintenance" {
		t.Fatal(recorded, err)
	}
	page, err := store.inbox(t.Context(), "bob", "jobs", "", "", 0, false)
	if err != nil || len(page.Items) != 2 || page.Items[0].Job != 42 || page.Items[0].Kind != "cancel-job" || !strings.Contains(string(page.Items[0].Details), `"reason":"maintenance"`) {
		t.Fatal(page, err)
	}
	page, err = store.inbox(t.Context(), "alice", "jobs", "", "", 0, false)
	if err != nil || len(page.Items) != 0 {
		t.Fatal(page, err)
	}
	j = job{ID: 42, Name: "test", Status: "pending", SubmissionTime: "2026-12-10T12:00:00"}
	waiting := strings.Replace(hold, "hold-job", "cancel-job", 1) + "&reason=cleanup"
	ticket = preview(waiting)
	j.Status = "held"
	request(adminConfirmPath, ticket, 409)
	request(adminConfirmPath, preview(waiting), 204)
	if calls != "cancel-job cancel-job " {
		t.Fatal(calls)
	}
	j.Status = "error"
	if _, err := store.db.Exec(`CREATE TRIGGER reject_notice BEFORE INSERT ON ageui_inbox BEGIN SELECT RAISE(FAIL, 'test'); END`); err != nil {
		t.Fatal(err)
	}
	ticket = preview(waiting)
	if got := strings.TrimSpace(request(adminConfirmPath, ticket, 200)); got != `{"notified":false}` {
		t.Fatal(got)
	}
	request(adminConfirmPath, ticket, 409)
	if calls != "cancel-job cancel-job cancel-job " {
		t.Fatal(calls)
	}
	a.changeJob = func(context.Context, string, int, string) error { return context.DeadlineExceeded }
	request(adminConfirmPath, preview(waiting), 502)
}

func TestAdminActionsJobList(t *testing.T) {
	held := true
	q, n := "compute.q", "n1"
	cache := jobCache{byOwner: map[string][]job{"bob": {{ID: 42, Status: "running", Queue: &q, Node: &n, StartTime: "2026-12-10T12:05:00", StartedAt: 1, ExecutionAction: "suspend-job", OperatorHold: &held, UserHold: &held}}}}
	own, _, _, _ := cache.list("bob", false, false)
	if own.([]job)[0].OperatorHold != nil || own.([]job)[0].ExecutionAction != "" {
		t.Fatal("unexpected operator metadata")
	}
	for _, admin := range []bool{false, true} {
		all, _, _, _ := cache.list("alice", true, admin)
		row := all.([]clusterJob)[0]
		if row.CanReschedule != admin || row.UserHold != nil || (row.OperatorHold != nil) != admin || (row.ExecutionAction != "") != admin {
			t.Fatal(row)
		}
	}
}

func TestAdminActionsJobExecutionStates(t *testing.T) {
	for _, tc := range []struct{ state, extra, want string }{
		{"r", "", "suspend-job"}, {"Rr", "", "suspend-job"}, {"s", "", "resume-job"}, {"Rs", "", "resume-job"},
		{"S", "", ""}, {"T", "", ""}, {"sS", "", ""}, {"sT", "", ""}, {"t", "", ""}, {"dr", "", ""}, {"hr", "", ""}, {"", "", ""},
		{"r", "<tasks>1-10</tasks>", "suspend-job"}, {"s", "<JAT_task_number>2</JAT_task_number>", "resume-job"},
	} {
		xml := `<job_info><queue_info><job_list state="running"><JB_job_number>42</JB_job_number><JB_owner>bob</JB_owner><queue_name>compute.q@n1.example.org</queue_name><JAT_start_time>2026-12-10T12:05:00</JAT_start_time><state>` + tc.state + `</state>` + tc.extra + `</job_list></queue_info></job_info>`
		jobs, err := gridengine.ParseJobs([]byte(xml), true)
		if err != nil || len(jobs["bob"]) != 1 || jobs["bob"][0].ExecutionAction != tc.want || canReschedule(&jobs["bob"][0]) != (tc.want == "suspend-job") {
			t.Fatal(tc, jobs, err)
		}
	}
}
