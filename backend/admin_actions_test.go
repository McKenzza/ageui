package main

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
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

func TestAdminActionsConfig(t *testing.T) {
	t.Setenv("AGEUI_ADMIN_QUEUE_ACTIONS", "")
	t.Run("queue opt-in", func(t *testing.T) {
		t.Setenv("AGEUI_ADMIN_ACTIONS", "false")
		for _, test := range []struct {
			env, args        string
			enabled, invalid bool
		}{
			{"true", "", false, true}, {"true", "--admin-actions", true, false}, {"invalid", "--admin-actions", false, true},
			{"invalid", "--admin-actions --admin-queue-actions=false", false, false}, {"", "--admin-actions --admin-queue-actions", true, false},
		} {
			t.Setenv("AGEUI_ADMIN_QUEUE_ACTIONS", test.env)
			cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), strings.Fields(test.args))
			if (err != nil) != test.invalid || err == nil && cfg.adminQueueActions != test.enabled {
				t.Fatal(test, err)
			}
		}
	})

	for _, tc := range []struct {
		env, flag     string
		want, invalid bool
	}{
		{"", "", false, false}, {"true", "", true, false}, {"true", "--admin-actions=false", false, false}, {"false", "--admin-actions", true, false}, {"maybe", "", false, true}, {"invalid", "--admin-actions=false", false, false},
	} {
		t.Setenv("AGEUI_ADMIN_ACTIONS", tc.env)
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), strings.Fields(tc.flag))
		if (err != nil) != tc.invalid || cfg.adminActions != tc.want {
			t.Fatal(tc, err)
		}
	}
}

func TestAdminActions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("qconf", `#!/bin/sh
case "$1" in
 -mattr) echo "$# $*" >> "$FIXTURE/slots";;
 -sm) cat "$FIXTURE/managers";;
 -so) cat "$FIXTURE/operators";;
 *) exit 1;;
esac
`)
	write("qhost", `#!/bin/sh
[ "$1" = -xml ] && [ "$2" = -q ] || exit 1
if [ -f "$FIXTURE/revoke" ]; then echo bob > "$FIXTURE/operators"; fi
cat "$FIXTURE/hosts"
`)
	const report = `<qhost><host name="n1.example.org"><queue name="batch.q"><queuevalue name="slots_used">3</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string">d</queuevalue></queue></host></qhost>`
	write("hosts", report)
	write("managers", "bob")
	write("operators", "alice")
	a := application{origin: localOrigin, clusterID: "test", adminUsers: map[string]bool{"carol": true}}
	a.roles.Store(&gridRoles{managers: map[string]bool{"bob": true}, operators: map[string]bool{"alice": true}})
	for token, owner := range map[string]string{"first": "alice", "second": "alice", "admin": "carol", "manager": "bob"} {
		a.sessions.start(token, owner, time.Now().Add(time.Hour))
	}
	post := func(path, token, origin, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body)
		}
		return w
	}
	const body = "action=check-node&node=n1.example.org"
	post(adminPreviewPath, "first", localOrigin, body, 403)
	a.admin = &adminActions{engine: &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"FIXTURE=" + dir, "PATH=/usr/bin:/bin"}}}
	queueAccess := func(token string, want bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/profile", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		var res struct{ AdminQueueActions, AdminQueueClear, AdminQueueSlots, QueueState bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.QueueState != want || res.AdminQueueActions != want || res.AdminQueueClear != want || res.AdminQueueSlots != (want && token == "manager") {
			t.Fatalf("profile status %d, queue access %v, want %v", w.Code, res.AdminQueueActions, want)
		}
	}
	queueAccess("first", false)
	post(adminPreviewPath, "missing", localOrigin, body, 401)
	post(adminPreviewPath, "first", "https://other.example.org", body, 403)
	post(adminPreviewPath, "admin", localOrigin, body, 403)
	post(adminPreviewPath, "manager", localOrigin, body, 200)
	for _, bad := range []string{"action=disable&node=n1", body + "&node=n2", body + "&owner=bob", "action=check-node&node=*", "action=check-node&node=-help"} {
		post(adminPreviewPath, "first", localOrigin, bad, 400)
	}
	preview := func() string {
		t.Helper()
		w := post(adminPreviewPath, "first", localOrigin, body, 200)
		var plan struct {
			Targets      []nodeQueue
			Confirmation string
			Expires      int64
		}
		if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || len(plan.Targets) != 1 || plan.Targets[0].Name != "batch.q@n1.example.org" || plan.Confirmation == "" || plan.Expires <= time.Now().Unix() {
			t.Fatal("invalid preview", err)
		}
		return body + "&confirmation=" + url.QueryEscape(plan.Confirmation)
	}
	confirm := func(ticket string, want int) { t.Helper(); post(adminConfirmPath, "first", localOrigin, ticket, want) }
	t.Run("fresh PostgreSQL override", func(t *testing.T) {
		dsn := os.Getenv("AGEUI_TEST_HA_DSN")
		if dsn == "" {
			t.Skip("requires disposable PostgreSQL")
		}
		s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: fmt.Sprintf("admin-override-%d", time.Now().UnixNano())})
		if err != nil {
			t.Fatal(err)
		}
		defer s.db.Close()
		ctx := t.Context()
		if err := s.initAppRoles(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.ensureInbox(ctx); err != nil {
			t.Fatal(err)
		}
		a.permissions = &permissionCache{store: s}
		a.shares = s
		defer func() { a.permissions = nil; a.shares = nil }()
		if err := a.permissions.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		a.admin.queueChanges = true
		defer func() { a.admin.queueChanges = false }()
		const action = "action=enable-queues&node=n1.example.org&queue=batch.q"
		var previewResult struct{ Confirmation string }
		w := post(adminPreviewPath, "first", localOrigin, action, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &previewResult); err != nil {
			t.Fatal(err)
		}
		ticket := action + "&confirmation=" + url.QueryEscape(previewResult.Confirmation)
		defer s.db.Exec("DELETE FROM ageui_role_permissions WHERE cluster_id=$1", s.cluster)
		if _, err := s.db.Exec("INSERT INTO ageui_role_permissions VALUES ($1,'operator','queues.read',false)", s.cluster); err != nil {
			t.Fatal(err)
		}
		confirm(ticket, 403)
	})
	store, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(dir, "audit.db"), clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.initAudit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := store.ensureInbox(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.shares, a.auditDays = store, 90
	t.Run("queue card", func(t *testing.T) {
		defer func() { a.admin.queueChanges = false; write("hosts", report) }()
		const all = "scope=queue&action=enable-queues&queue=batch.q"
		const one = "scope=instance&action=enable-queues&queue=batch.q&node=n1.example.org"
		post(adminPreviewPath, "first", localOrigin, all, 403)
		a.admin.queueChanges = true
		post(adminPreviewPath, "admin", localOrigin, all, 403)
		for _, bad := range []string{all + "&node=n1", all + "&scope=queue", all + "&batch=1", one + "&node=n2", all + "&queue=other", "scope=instance&action=enable-queues&queue=batch.q", "scope=queue&action=set-queue-slots&slots=2&queue=batch.q", "scope=queue&action=drain&reason=x"} {
			post(adminPreviewPath, "first", localOrigin, bad, 400)
		}
		write("qmod", `#!/bin/sh
echo "$*" >> "$FIXTURE/card-calls"
`)
		host := strings.TrimSuffix(strings.TrimPrefix(report, "<qhost>"), "</qhost>")
		second := strings.Replace(host, "n1.", "n2.", 1)
		third := strings.Replace(host, "n1.", "n3.", 1)
		hosts := "<qhost>" + second + host + strings.Replace(third, ">d<", "><", 1) + "</qhost>"
		write("hosts", hosts)
		preview := func(body string, n int) string {
			t.Helper()
			w := post(adminPreviewPath, "first", localOrigin, body, 200)
			var res struct {
				Confirmation string
				Items        []batchItem
			}
			if json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res.Items) != n || res.Confirmation == "" {
				t.Fatal(w.Body)
			}
			return "&confirmation=" + res.Confirmation
		}
		post(adminPreviewPath, "first", localOrigin, strings.Replace(all, "batch.q", "absent.q", 1), 404)
		empty := post(adminPreviewPath, "first", localOrigin, strings.Replace(all, "enable-queues", "clear-queue-errors", 1), 200)
		var noTargets struct {
			Confirmation string
			Items        []batchItem
		}
		if json.Unmarshal(empty.Body.Bytes(), &noTargets) != nil || noTargets.Confirmation != "" || len(noTargets.Items) != 3 || noTargets.Items[0].Status != "batchState" {
			t.Fatal(empty.Body)
		}
		confirm(one+preview(all, 3), 409)
		stale := preview(all, 3)
		write("hosts", report)
		confirm(all+stale, 409)
		write("hosts", hosts)
		ticket := all + preview(all, 3)
		confirm(ticket, 204)
		confirm(ticket, 409)
		confirm(one+preview(one, 1), 204)
		if _, err := store.db.Exec("INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,'n1.example.org','card','alice','test',1,'[]')", store.cluster); err != nil {
			t.Fatal(err)
		}
		defer store.db.Exec("DELETE FROM ageui_drain WHERE cluster_id=$1 AND run_id='card'", store.cluster)
		confirm(all+preview(all, 3), 204)
		var audited int
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='enable-queues.confirm' AND target='batch.q' AND prior='batch.q@n2.example.org' AND result='success'").Scan(&audited); err != nil || audited != 1 {
			t.Fatal(audited, err)
		}
		write("qmod", "#!/bin/sh\nexit 1\n")
		failed := all + preview(all, 3)
		confirm(failed, 502)
		confirm(failed, 409)
		got, err := os.ReadFile(filepath.Join(dir, "card-calls"))
		if err != nil || string(got) != "-e batch.q@n1.example.org,batch.q@n2.example.org\n-e batch.q@n1.example.org\n-e batch.q@n2.example.org\n" {
			t.Fatal(string(got), err)
		}
	})
	t.Run("batch", func(t *testing.T) {
		defer func() { a.admin.queueChanges = false; write("hosts", report) }()
		const base = "batch=1&action=enable-queues&queue=batch.q&node=b1.example.org&node=b2.example.org&node=missing"
		post(adminPreviewPath, "first", localOrigin, base, 403)
		a.admin.queueChanges = true
		for _, bad := range []string{"&batch=1", "&node=missing", "&node=*", "&queue=other", "&node=", strings.Repeat("&node=x", 65)} {
			post(adminPreviewPath, "first", localOrigin, base+bad, 400)
		}
		post(adminPreviewPath, "first", localOrigin, strings.Replace(base, "enable-queues", "set-queue-slots", 1)+"&slots=8", 403)
		hosts := strings.ReplaceAll(strings.TrimSuffix(report, "</qhost>"), "n1.", "b1.") + strings.Replace(strings.TrimPrefix(report, "<qhost>"), "n1.", "b2.", 1)
		write("hosts", hosts)
		write("qmod", `#!/bin/sh
echo "$*" >> "$FIXTURE/batch-calls"
[ "$2" != "batch.q@b2.example.org" ]
`)
		preview := func() string {
			t.Helper()
			w := post(adminPreviewPath, "first", localOrigin, base, 200)
			var res struct {
				Confirmation string
				Items        []batchItem
				Affected     int
			}
			if json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Confirmation == "" || len(res.Items) != 3 || res.Items[2].Status != "batchMissing" || res.Affected != 32 {
				t.Fatal(w.Body)
			}
			return base + "&confirmation=" + res.Confirmation
		}
		first := preview()
		post(adminConfirmPath, "first", localOrigin, strings.Replace(first, "&node=missing", "", 1), 409)
		stale := preview()
		write("hosts", report)
		post(adminConfirmPath, "first", localOrigin, stale, 409)
		write("hosts", hosts)
		ticket := preview()
		post(adminConfirmPath, "first", localOrigin, ticket, 202)
		post(adminConfirmPath, "first", localOrigin, ticket, 409)
		history := func(token string) []batchReport {
			t.Helper()
			req := httptest.NewRequest("GET", "/api/admin/batches", nil)
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			var data []batchReport
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
				t.Fatal(w.Code, w.Body)
			}
			return data
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			data := history("first")
			if len(data) != 1 {
				t.Fatal(data)
			}
			r := data[0]
			if r.Finished {
				if r.Results["missing"] != "batchMissing" || r.Results["b1.example.org"] != "auditSuccess" || r.Results["b2.example.org"] != "adminUncertain" {
					t.Fatal(r)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(r)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(history("manager")) != 0 {
			t.Fatal("cross-user history")
		}
		got, err := os.ReadFile(filepath.Join(dir, "batch-calls"))
		if err != nil || string(got) != "-e batch.q@b1.example.org\n-e batch.q@b2.example.org\n" {
			t.Fatal(string(got), err)
		}
		var count int
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='enable-queues.confirm' AND request_id IN (SELECT request_id FROM ageui_audit WHERE action='batch.confirm' AND result='success')").Scan(&count); err != nil || count != 2 {
			t.Fatal(count, err)
		}
	})
	t.Run("batch rechecks permissions between commands", func(t *testing.T) {
		defer func() { a.admin.queueChanges = false; write("hosts", report); write("operators", "alice") }()
		a.admin.queueChanges = true
		hosts := strings.ReplaceAll(report, "n1.", "c1.")
		write("hosts", strings.TrimSuffix(hosts, "</qhost>")+strings.Replace(strings.TrimPrefix(hosts, "<qhost>"), "c1.", "c2.", 1))
		write("qmod", `#!/bin/sh
echo "$*" >> "$FIXTURE/revoked-calls"
echo bob > "$FIXTURE/operators"
`)
		const fields = "batch=1&action=enable-queues&queue=batch.q&node=c1.example.org&node=c2.example.org"
		var preview struct{ Confirmation string }
		w := post(adminPreviewPath, "first", localOrigin, fields, 200)
		if json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.Confirmation == "" {
			t.Fatal(w.Body)
		}
		w = post(adminConfirmPath, "first", localOrigin, fields+"&confirmation="+preview.Confirmation, 202)
		var result batchReport
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for !a.admin.busy.TryLock() {
			if time.Now().After(deadline) {
				t.Fatal("worker timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
		a.admin.busy.Unlock()
		var data string
		if err := store.db.QueryRow("SELECT report FROM ageui_batch WHERE id=$1", result.ID).Scan(&data); err != nil || json.Unmarshal([]byte(data), &result) != nil || !result.Finished || result.Results["c2.example.org"] != "accessDenied" {
			t.Fatal(data, err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "revoked-calls")); err != nil || string(got) != "-e batch.q@c1.example.org\n" {
			t.Fatal(string(got), err)
		}
	})
	t.Run("queue slots", func(t *testing.T) {
		defer func() { a.admin.queueChanges = false; write("hosts", report); write("managers", "bob") }()
		const base = "action=set-queue-slots&node=n1.example.org&queue=batch.q&slots="
		request := func(value string, want int) string {
			t.Helper()
			w := post(adminPreviewPath, "manager", localOrigin, base+value, want)
			var res struct {
				Confirmation string
				Slots        int
			}
			if want == 200 && (json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Slots != 8 || res.Confirmation == "") {
				t.Fatal(w.Body)
			}
			return "&confirmation=" + url.QueryEscape(res.Confirmation)
		}
		request("8", 403)
		a.admin.queueChanges = true
		post(adminPreviewPath, "first", localOrigin, base+"8", 403)
		for _, bad := range []string{"", "0", "01", "-1", "65536", "1.5", "8&slots=9", "8&queue=other"} {
			request(bad, 400)
		}
		request("8", 409)
		hosts := strings.Replace(report, "</queue>", `<queuevalue name="slots_resv">2</queuevalue></queue>`, 1)
		write("hosts", hosts)
		request("4", 409)
		request("16", 409)
		apply := func(body string, want int) {
			t.Helper()
			post(adminConfirmPath, "manager", localOrigin, base+body, want)
		}
		apply("9"+request("8", 200), 409)
		ticket := "8" + request("8", 200)
		write("hosts", strings.Replace(hosts, ">16<", ">15<", 1))
		apply(ticket, 409)
		ticket = "8" + request("8", 200)
		write("managers", "carol")
		apply(ticket, 403)
		write("managers", "bob")
		ticket = "8" + request("8", 200)
		apply(ticket, 204)
		apply(ticket, 409)
		var count int
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='set-queue-slots.confirm' AND result='success' AND target='batch.q@n1.example.org' AND prior='15' AND subsequent='8'").Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "slots")); err != nil || string(got) != "5 -mattr queue slots [n1.example.org=8] batch.q\n" {
			t.Fatal(string(got), err)
		}
	})
	t.Run("queue changes", func(t *testing.T) {
		defer func() { a.admin.queueChanges = false; write("hosts", report); write("operators", "alice") }()
		write("qmod", `#!/bin/sh
[ "$#" = 2 ] || exit 1
echo "$1 $2" >> "$FIXTURE/calls"
[ ! -f "$FIXTURE/fail" ]
`)
		const enable = "action=enable-queues&node=n1.example.org&queue=batch.q"
		const disable = "action=disable-queues&node=n1.example.org&queue=batch.q"
		check := func(body string, want int) string {
			t.Helper()
			w := post(adminPreviewPath, "first", localOrigin, body, want)
			var res struct{ Confirmation string }
			if want == 200 && (json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Confirmation == "") {
				t.Fatal(w.Body)
			}
			return body + "&confirmation=" + url.QueryEscape(res.Confirmation)
		}
		const clearErrors = "action=clear-queue-errors&node=n1.example.org&queue=batch.q"
		check(clearErrors, 403)
		check(enable, 403)
		a.admin.queueChanges = true
		queueAccess("first", true)
		queueAccess("manager", true)
		queueAccess("admin", false)
		post(adminPreviewPath, "admin", localOrigin, enable, 403)
		for _, bad := range []string{"&queue=batch.q", "&queue=*", "&queue=other@host", "&queue=-help", "&queue=x,y", "&queue=", "&flag=-f"} {
			check(enable+bad, 400)
		}
		check(disable, 409)
		check(enable+"&queue=missing", 409)
		ticket := check(enable, 200)
		confirm(ticket+"&queue=missing", 409)
		confirm(ticket, 409)
		ticket = check(enable, 200)
		write("operators", "bob")
		confirm(ticket, 403)
		write("operators", "alice")
		ticket = check(enable, 200)
		write("hosts", strings.Replace(report, ">3<", ">4<", 1))
		confirm(ticket, 409)
		write("hosts", report)
		if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
			t.Fatal("unexpected qmod")
		}
		ticket = check(enable, 200)
		confirm(ticket, 204)
		confirm(ticket, 409)
		var count int
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='enable-queues.confirm' AND target='n1.example.org' AND prior='batch.q' AND result='success'").Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		enabled := strings.Replace(report, ">d<", "><", 1)
		extra := strings.ReplaceAll(enabled[strings.Index(enabled, "<queue "):strings.Index(enabled, "</host>")], "batch.q", "long.q")
		write("hosts", strings.Replace(enabled, "</host>", extra+"</host>", 1))
		ticket = check(disable+"&queue=long.q", 200)
		confirm(strings.Replace(ticket, "&queue=long.q", "", 1), 409)
		confirm(check(disable+"&queue=long.q", 200), 204)
		write("fail", "1")
		ticket = check(disable, 200)
		confirm(ticket, 502)
		confirm(ticket, 409)
		calls, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil || string(calls) != "-e batch.q@n1.example.org\n-d batch.q@n1.example.org,long.q@n1.example.org\n-d batch.q@n1.example.org\n" {
			t.Fatalf("calls=%q err=%v", calls, err)
		}
		if err := os.Remove(filepath.Join(dir, "fail")); err != nil {
			t.Fatal(err)
		}
		const suspend = "action=suspend-queues&node=n1.example.org&queue=batch.q"
		const resume = "action=resume-queues&node=n1.example.org&queue=batch.q"
		const start = "action=drain&node=n1.example.org"
		const stop = "action=cancel-drain&node=n1.example.org"
		check(start, 400)
		check(start+"&reason=+", 400)
		check(stop, 409)
		write("hosts", strings.Replace(report, "</host>", extra+"</host>", 1))
		ticket = check(start+"&reason=repair", 200)
		confirm(strings.Replace(ticket, "repair", "other", 1), 409)
		confirm(check(start+"&reason=repair", 200), 204)
		check(enable, 409)
		write("hosts", strings.Replace(report, ">d<", ">dE<", 1))
		check(clearErrors, 409)
		check(suspend, 409)
		check(resume, 409)
		check(start+"&reason=repair", 409)
		ctx := t.Context()
		disabled := strings.Replace(report, "</host>", strings.Replace(extra, "></queuevalue></queue>", ">d</queuevalue></queue>", 1)+"<job name='42'/></host>", 1)
		write("hosts", disabled)
		if err := a.refreshDrains(ctx); err != nil {
			t.Fatal(err)
		}
		d, err := store.drain(ctx, "n1.example.org")
		if err != nil || d == nil || d.Owner != "alice" || d.Reason != "repair" || d.Progress == nil || d.Progress.Jobs != 1 || d.Progress.Slots != 6 || !d.Progress.Disabled {
			t.Fatal(d, err)
		}
		write("hosts", strings.ReplaceAll(strings.Replace(disabled, "<job name='42'/>", "", 1), ">3<", ">0<"))
		for range 2 {
			if err := a.refreshDrains(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_inbox WHERE owner='alice' AND kind='drain-ready'").Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		status := func(token string, want int) *nodeDrain {
			t.Helper()
			req := httptest.NewRequest("GET", "/api/admin/drain?node=n1.example.org", nil)
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			var got *nodeDrain
			if w.Code != want || want == 200 && json.Unmarshal(w.Body.Bytes(), &got) != nil {
				t.Fatal(w.Code, w.Body)
			}
			return got
		}
		status("admin", 403)
		if got := status("first", 200); got == nil || got.Owner != "alice" || got.Progress == nil || got.Progress.Slots != 0 {
			t.Fatal(got)
		}
		write("fail", "1")
		ticket = check(stop, 200)
		confirm(ticket, 502)
		confirm(ticket, 409)
		if got := status("first", 200); got == nil || !got.Cancelling {
			t.Fatal(got)
		}
		if err := os.Remove(filepath.Join(dir, "fail")); err != nil {
			t.Fatal(err)
		}
		confirm(check(stop, 200), 204)
		calls, err = os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil || !strings.HasSuffix(string(calls), "-d long.q@n1.example.org\n-e long.q@n1.example.org\n-e long.q@n1.example.org\n") {
			t.Fatal(string(calls), err)
		}
		check(stop, 409)
		if got := status("first", 200); got != nil {
			t.Fatal(got)
		}
		write("hosts", report)
		check(resume, 409)
		check(suspend, 503)
		write("qstat", `#!/bin/sh
[ "$*" = "-xml -u * -f -g t -q batch.q@n1.example.org" ] || exit 1
cat "$FIXTURE/jobs"
`)
		write("jobs", "<job_info/>")
		check(suspend, 503)
		const jobs = `<job_info><queue_info><Queue-List><name>batch.q@n1.example.org</name>
 <job_list><JB_job_number>31</JB_job_number><JB_owner>alice</JB_owner><tasks>2</tasks><state>r</state></job_list>
 <job_list><JB_job_number>42</JB_job_number><JB_owner>bob</JB_owner><state>r</state></job_list>
 </Queue-List></queue_info></job_info>`
		write("jobs", jobs)
		previewImpact := func(want string) {
			t.Helper()
			w := post(adminPreviewPath, "first", localOrigin, suspend, 200)
			var plan adminPlan
			if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			impact := plan.Impact["batch.q@n1.example.org"]
			if impact.Count != 2 || strings.Join(impact.Jobs, ",") != want {
				t.Fatal(impact)
			}
		}
		wBatch := post(adminPreviewPath, "first", localOrigin, suspend+"&batch=1", 200)
		var batch struct {
			Items        []batchItem
			Confirmation string
		}
		if json.Unmarshal(wBatch.Body.Bytes(), &batch) != nil || len(batch.Items) != 1 || batch.Items[0].Jobs != 2 || strings.Contains(wBatch.Body.String(), "bob") {
			t.Fatal(wBatch.Body)
		}
		write("jobs", strings.Replace(jobs, ">42<", ">43<", 1))
		post(adminConfirmPath, "first", localOrigin, suspend+"&batch=1&confirmation="+batch.Confirmation, 409)
		write("jobs", jobs)
		previewImpact("31.2")
		a.allowClusterJobs = true
		previewImpact("31.2,42")
		a.allowClusterJobs = false
		ticket = check(suspend, 200)
		write("jobs", strings.Replace(jobs, ">42<", ">43<", 1))
		confirm(ticket, 409)
		confirm(ticket, 409)
		confirm(check(suspend, 200), 204)
		for _, state := range []string{"S", "C", "A", "sS", "sC", "sA"} {
			write("hosts", strings.Replace(report, ">d<", ">"+state+"<", 1))
			check(suspend, 409)
			check(resume, 409)
		}
		write("hosts", strings.Replace(report, ">d<", ">ds<", 1))
		check(suspend, 409)
		confirm(check(resume, 200), 204)
		calls, err = os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil || !strings.HasSuffix(string(calls), "-sq batch.q@n1.example.org\n-usq batch.q@n1.example.org\n") {
			t.Fatal(string(calls), err)
		}
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action IN ('suspend-queues.confirm','resume-queues.confirm') AND result='success' AND prior='batch.q'").Scan(&count); err != nil || count != 2 {
			t.Fatal(count, err)
		}
		t.Run("clear queue errors", func(t *testing.T) {
			check(clearErrors, 409)
			check(clearErrors+"&queue=batch.q", 400)
			check(clearErrors+"&queue=*", 400)
			failed := strings.Replace(report, ">d<", ">dsE<", 1)
			write("hosts", strings.Replace(failed, "</host>", extra+"</host>", 1))
			post(adminPreviewPath, "admin", localOrigin, clearErrors, 403)
			check(clearErrors+"&queue=long.q", 409)
			ticket := check(clearErrors, 200)
			write("hosts", report)
			confirm(ticket, 409)
			write("hosts", failed)
			confirm(ticket, 409)
			ticket = check(clearErrors, 200)
			write("operators", "bob")
			confirm(ticket, 403)
			write("operators", "alice")
			both := strings.Replace(failed, "</host>", strings.Replace(extra, "></queuevalue></queue>", ">E</queuevalue></queue>", 1)+"</host>", 1)
			write("hosts", both)
			ticket = check(clearErrors+"&queue=long.q", 200)
			confirm(ticket, 204)
			confirm(ticket, 409)
			updated, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || string(updated) != string(calls)+"-cq batch.q@n1.example.org,long.q@n1.example.org\n" {
				t.Fatal(string(updated), err)
			}
			if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='clear-queue-errors.confirm' AND result='success' AND prior='batch.q, long.q'").Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
			write("fail", "1")
			ticket = check(clearErrors, 200)
			confirm(ticket, 502)
			confirm(ticket, 409)
		})
	})

	ticket := preview()
	post(adminConfirmPath, "second", localOrigin, ticket, 409)
	confirm(ticket, 204)
	confirm(ticket, 409)
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM ageui_audit WHERE username='alice' AND grid_role='operator' AND target='n1.example.org' AND action='check-node.confirm' AND result='success'`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	a.shares = nil
	old := preview()
	ticket = preview()
	confirm(old, 409)
	write("hosts", strings.Replace(report, ">3<", ">4<", 1))
	confirm(ticket, 409)
	write("hosts", report)
	confirm(ticket, 409)
	ticket = preview()
	write("revoke", "yes")
	confirm(ticket, 403)
	if err := os.Remove(filepath.Join(dir, "revoke")); err != nil {
		t.Fatal(err)
	}
	write("operators", "alice")
	ticket = preview()
	a.admin.busy.Lock()
	confirm(ticket, 409)
	a.admin.busy.Unlock()
	for key, c := range a.admin.pending {
		c.expires = time.Now().Add(-time.Second)
		a.admin.pending[key] = c
	}
	confirm(ticket, 409)
	write("operators", "alice is not an operator")
	post(adminPreviewPath, "first", localOrigin, body, 503)
	if err := os.Remove(filepath.Join(dir, "operators")); err != nil {
		t.Fatal(err)
	}
	post(adminPreviewPath, "manager", localOrigin, body, 503)
}

func TestAdminActionsHA(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, adminConfirmationSchema); err != nil {
		t.Fatal(err)
	}
	cluster := fmt.Sprintf("admin-%d", time.Now().UnixNano())
	defer db.Exec("DELETE FROM ageui_admin_confirmation WHERE cluster=$1", cluster)
	replica := func(id string) *application { return &application{ha: &haCluster{db: db, actions: db, cluster: id}} }
	a, b := replica(cluster), replica(cluster)
	key := sha256.Sum256([]byte("session"))
	c := adminConfirmation{ticket: sha256.Sum256([]byte("ticket")), snapshot: sha256.Sum256([]byte("plan")), expires: time.Now().Add(time.Minute)}
	if err := a.saveAdminPreview(ctx, key, c); err != nil {
		t.Fatal(err)
	}
	for i, app := range []*application{replica(cluster + "-other"), b, a} {
		got, err := app.consumeAdminPreview(ctx, key, c.ticket)
		if err != nil || (i == 1) != bytes.Equal(got, c.snapshot[:]) {
			t.Fatal(i, err)
		}
	}
	// A live HA leader holds this lock throughout its term.
	leader, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer leader.Rollback()
	if _, err = leader.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926043,hashtext($1))", cluster); err != nil {
		t.Fatal(err)
	}
	unlock, err := a.lockAdminAction(ctx)
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	defer unlock()
	if release, err := b.lockAdminAction(ctx); err != nil || release != nil {
		t.Fatal("concurrent confirmation", err)
	}
}

func TestDrainPersistence(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			cfg := metricsConfig{driver: driver, clusterID: fmt.Sprint(time.Now().UnixNano()), sqlitePath: filepath.Join(t.TempDir(), "drains.db"), postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN")}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("requires disposable PostgreSQL")
			}
			ctx := t.Context()
			open := func() *jobShareStore {
				s, err := openJobShares(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.db.Close() })
				if err := s.ensureInbox(ctx); err != nil {
					t.Fatal(err)
				}
				return s
			}
			a := application{shares: open()}
			// An already disabled host needs tracking without a qmod command.
			if err := a.applyQueues(ctx, adminPlan{Action: "drain", Node: "n1", Reason: "service"}, "alice"); err != nil {
				t.Fatal(err)
			}
			s := open()
			d, err := s.drain(ctx, "n1")
			if err != nil || d == nil || d.Reason != "service" || len(d.Targets) != 0 {
				t.Fatal(d, err)
			}
			for _, id := range []string{"old", d.ID, d.ID} {
				if err := s.saveProgress(ctx, "n1", id, "alice", drainProgress{Checked: time.Now().Unix(), Disabled: true}); err != nil {
					t.Fatal(err)
				}
			}
			var count int
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_inbox WHERE cluster_id=$1 AND kind='drain-ready'", cfg.clusterID).Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
			cfg.clusterID += "-other"
			if d, err := open().drain(ctx, "n1"); err != nil || d != nil {
				t.Fatal(d, err)
			}
		})
	}
}
