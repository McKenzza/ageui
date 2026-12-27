package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminActionsQueueEdit(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("manager", "bob")
	write("seq_no", "10")
	write("slots", "8")
	write("priority", "0")
	write("qhost", `#!/bin/sh
cat "$FIXTURE/hosts"`)
	const hosts = `<qhost><host name="n2.example.org"><queue name="compute.q"><queuevalue name="slots_used">3</queuevalue><queuevalue name="slots_resv">2</queuevalue><queuevalue name="slots">8</queuevalue><queuevalue name="state_string"></queuevalue></queue></host></qhost>`
	write("hosts", hosts)
	write("other", "NONE")
	write("qconf", `#!/bin/sh
set -eu
case "$1" in
 -sm) cat "$FIXTURE/manager";;
 -so) echo alice;;
 -sq)
 [ "$#" = 2 ] && [ "$2" = compute.q ] || exit 1
 echo "qname compute.q"
 echo "hostlist @all"
 echo "seq_no $(cat "$FIXTURE/seq_no"),[@gpu=20],[n1.example.org=30]"
 echo "slots $(cat "$FIXTURE/slots"),[@gpu=16]"
 echo "priority $(cat "$FIXTURE/priority"),[n1.example.org=-5]"
 echo "calendar $(cat "$FIXTURE/other")"
 ;;
 -mattr)
 echo "$# $*" >> "$FIXTURE/calls"
 [ ! -f "$FIXTURE/ignore" ] || exit 0
 echo "$4" > "$FIXTURE/$3"
 ;;
 *) exit 1;;
esac`)
	store, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(dir, "edit.db"), clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err = store.initAudit(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := application{origin: localOrigin, clusterID: "test", shares: store, auditDays: 90, admin: &adminActions{engine: &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"FIXTURE=" + dir, "PATH=/usr/bin:/bin"}}}}
	a.roles.Store(&gridRoles{managers: map[string]bool{"bob": true}, operators: map[string]bool{"alice": true}})
	for _, name := range []string{"bob", "alice"} {
		a.sessions.start(name, name, time.Now().Add(time.Hour))
	}
	request := func(owner, path, body string, want int) string {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", localOrigin)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: owner})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d %s", path, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	read := func() string {
		var cfg struct{ Revision string }
		if err := json.Unmarshal([]byte(request("bob", "/api/queues/config?queue=compute.q", "", 200)), &cfg); err != nil || len(cfg.Revision) != 64 {
			t.Fatal(cfg, err)
		}
		return "action=configure-queue&queue=compute.q&field=seq_no&revision=" + cfg.Revision + "&value="
	}
	base := read()
	request("bob", adminPreviewPath, base+"12", 403)
	a.admin.queueChanges = true
	request("alice", adminPreviewPath, base+"12", 403)
	for _, user := range []string{"alice", "bob"} {
		var profile struct{ QueueConfigEdit bool }
		if json.Unmarshal([]byte(request(user, "/api/profile", "", 200)), &profile) != nil || profile.QueueConfigEdit != (user == "bob") {
			t.Fatal(user, profile)
		}
	}
	for _, bad := range []string{"-1", "1.5", "01", "4294967296", "1&queue=other", "2&node=n", "1&bulk=1", "1&value=2", "1%2C%5Bx%3D0%5D"} {
		request("bob", adminPreviewPath, base+bad, 400)
	}
	request("bob", adminPreviewPath, strings.Replace(base, "seq_no", "prolog", 1)+"1", 400)
	request("bob", adminPreviewPath, base+"10", 409)
	preview := func() string {
		t.Helper()
		var plan struct{ Before, After, Confirmation string }
		data := request("bob", adminPreviewPath, base+"12", 200)
		if json.Unmarshal([]byte(data), &plan) != nil || plan.Before != "10,[@gpu=20],[n1.example.org=30]" || plan.After != "12,[@gpu=20],[n1.example.org=30]" || plan.Confirmation == "" {
			t.Fatal(data)
		}
		return "&confirmation=" + url.QueryEscape(plan.Confirmation)
	}
	request("bob", adminConfirmPath, base+"13"+preview(), 409)
	stale := preview()
	write("other", "weekdays")
	request("bob", adminConfirmPath, base+"12"+stale, 409)
	request("bob", adminPreviewPath, base+"12", 409)
	write("other", "NONE")
	denied := preview()
	write("manager", "carol")
	request("bob", adminConfirmPath, base+"12"+denied, 403)
	write("manager", "bob")
	ticket := preview()
	request("bob", adminConfirmPath, base+"12"+ticket, 204)
	request("bob", adminConfirmPath, base+"12"+ticket, 409)
	got, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || string(got) != "5 -mattr queue seq_no 12 compute.q\n" {
		t.Fatal(string(got), err)
	}
	var n int
	if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='configure-queue.confirm' AND target='compute.q' AND result='success' AND prior LIKE 'seq_no=10,%' AND subsequent LIKE 'seq_no=12,%'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	write("seq_no", "10")
	write("ignore", "")
	request("bob", adminConfirmPath, base+"12"+preview(), 502)

	if err := store.ensureInbox(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "ignore")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field, value, suffix string
		bad                  []string
	}{
		{"slots", "5", ",[@gpu=16]", []string{"0", "65536", "-1"}},
		{"priority", "-20", ",[n1.example.org=-5]", []string{"-21", "21", "-0", "1.2"}},
	} {
		prefix := strings.Replace(read(), "seq_no", tc.field, 1)
		for _, bad := range tc.bad {
			request("bob", adminPreviewPath, prefix+bad, 400)
		}
		body := prefix + tc.value
		var plan struct{ After, Confirmation string }
		previewChange := func() string {
			data := request("bob", adminPreviewPath, body, 200)
			if json.Unmarshal([]byte(data), &plan) != nil || plan.After != tc.value+tc.suffix {
				t.Fatal(data)
			}
			return body + "&confirmation=" + url.QueryEscape(plan.Confirmation)
		}
		if tc.field == "slots" {
			request("bob", adminPreviewPath, prefix+"4", 409)
			write("hosts", strings.Replace(hosts, ">8<", ">16<", 1))
			request("bob", adminPreviewPath, prefix+"4", 200)
			write("hosts", strings.Replace(hosts, ">8<", ">9<", 1))
			request("bob", adminPreviewPath, body, 409)
			write("hosts", hosts)
			if _, err := store.db.Exec("INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,'n2.example.org','edit','bob','test',1,'[]')", store.cluster); err != nil {
				t.Fatal(err)
			}
			request("bob", adminPreviewPath, body, 409)
			if _, err := store.db.Exec("DELETE FROM ageui_drain WHERE cluster_id=$1", store.cluster); err != nil {
				t.Fatal(err)
			}
			confirmation := previewChange()
			write("hosts", strings.Replace(hosts, ">2<", ">3<", 1))
			request("bob", adminConfirmPath, confirmation, 409)
			write("hosts", hosts)
		}
		request("bob", adminConfirmPath, previewChange(), 204)
	}
}
