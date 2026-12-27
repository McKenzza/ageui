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
	const aclSuffix = ",[@gpu=research,staff],[n1.example.org=NONE]"
	write("lists", "staff\nresearch\nguests\n")
	write("user_lists", "staff"+aclSuffix)
	write("xuser_lists", "NONE")
	write("members", "@all")
	write("gpu", "n1.example.org n2.example.org")
	write("catalog", "np_load_avg la DOUBLE >= YES NO 0 0\nmem_free mf MEMORY <= YES NO 0 0\narch a STRING == YES NO NONE 0")
	const overrides = ",[@gpu=np_load_avg=2,mem_free=4G],[n1.example.org=NONE]"
	write("load_thresholds", "np_load_avg=1.5"+overrides)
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
 -sel) printf 'global\ntemplate\nn1.example.org\nn2.example.org\nn3.example.org\n';;
 -shgrpl) printf '@all\n@gpu\n';;
 -shgrp_resolved)
 case "$2" in @all) echo n1.example.org;; @gpu) cat "$FIXTURE/gpu";; *) exit 1;; esac;;
 -aattr|-dattr)
 [ "$#" = 5 ] && [ "$2" = queue ] && [ "$3" = hostlist ] && [ "$5" = compute.q ] || exit 1
 case "$1:$4" in
 -aattr:@gpu) echo "@gpu, @all";;
 -dattr:@gpu) echo @all;;
 -dattr:@all) echo NONE;;
 -aattr:n2.example.org) echo n2.example.org;;
 *) exit 1;;
 esac > "$FIXTURE/members";;
 -sul) cat "$FIXTURE/lists";;
 -sc) cat "$FIXTURE/catalog";;
 -sm) cat "$FIXTURE/manager";;
 -so) echo alice;;
 -sq)
 [ "$#" = 2 ] && [ "$2" = compute.q ] || exit 1
 echo "qname compute.q"
 echo "hostlist $(cat "$FIXTURE/members")"
 echo "seq_no $(cat "$FIXTURE/seq_no"),[@gpu=20],[n1.example.org=30]"
 echo "slots $(cat "$FIXTURE/slots"),[@gpu=16]"
 echo "priority $(cat "$FIXTURE/priority"),[n1.example.org=-5]"
 echo "load_thresholds $(cat "$FIXTURE/load_thresholds")"
 echo "user_lists $(cat "$FIXTURE/user_lists")"
 echo "xuser_lists $(cat "$FIXTURE/xuser_lists")"
 echo "calendar $(cat "$FIXTURE/other")"
 ;;
 -rattr)
 [ "$#" = 5 ] && [ "$2" = queue ] && [ "$5" = compute.q ] || exit 1
 case "$3" in load_thresholds|user_lists|xuser_lists) echo "$4" > "$FIXTURE/$3";; *) exit 1;; esac
 ;;
 -mattr)
 case "$3" in load_thresholds|user_lists|xuser_lists) exit 1;; esac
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

	var cfg struct{ ThresholdResources map[string]string }
	if err := json.Unmarshal([]byte(request("bob", "/api/queues/config?queue=compute.q", "", 200)), &cfg); err != nil || len(cfg.ThresholdResources) != 2 || cfg.ThresholdResources["mem_free"] != "MEMORY" {
		t.Fatal(cfg, err)
	}
	prefix := func() string { return strings.Replace(read(), "seq_no", "load_thresholds", 1) }
	for _, bad := range []string{"arch=1", "unknown=3", "mem_free=2G,x=1", "np_load_avg=2G", "mem_free=-1", "np_load_avg=NaN", "mem_free=1;ls"} {
		request("bob", adminPreviewPath, prefix()+url.QueryEscape(bad), 400)
	}
	request("bob", adminPreviewPath, prefix()+"mem_free=NONE", 409)

	for _, tc := range []struct{ change, after string }{
		{"mem_free=8G", "np_load_avg=1.5,mem_free=8G"},
		{"np_load_avg=2", "np_load_avg=2,mem_free=8G"},
		{"mem_free=NONE", "np_load_avg=2"},
		{"np_load_avg=NONE", "NONE"},
		{"mem_free=1G", "mem_free=1G"},
	} {
		body := prefix() + url.QueryEscape(tc.change)
		var plan struct{ After, Confirmation, ResourceType string }
		data := request("bob", adminPreviewPath, body, 200)
		if json.Unmarshal([]byte(data), &plan) != nil || plan.After != tc.after+overrides || plan.ResourceType == "" {
			t.Fatal(data)
		}
		request("bob", adminConfirmPath, body+"&confirmation="+url.QueryEscape(plan.Confirmation), 204)
	}
	body := prefix() + "mem_free=2"
	var plan struct{ Confirmation string }
	if err := json.Unmarshal([]byte(request("bob", adminPreviewPath, body, 200)), &plan); err != nil {
		t.Fatal(err)
	}
	write("catalog", "mem_free mf INT <= YES NO 0 0")
	request("bob", adminConfirmPath, body+"&confirmation="+url.QueryEscape(plan.Confirmation), 409)
	write("catalog", "")
	request("bob", adminPreviewPath, body, 503)
	t.Run("access lists", func(t *testing.T) {
		get := func(user string) string { return request(user, "/api/queues/config?queue=compute.q", "", 200) }
		if strings.Contains(get("alice"), "accessLists") || !strings.Contains(get("bob"), `"accessLists":["guests","research","staff"]`) {
			t.Fatal("ACL catalog permissions")
		}
		acl := func(field string) string { return strings.Replace(read(), "seq_no", field, 1) }
		base := acl("user_lists")
		request("alice", adminPreviewPath, base+"remove=staff", 403)
		for _, bad := range []string{"add=NONE", "staff", "add=staff,guests", "add=[host=staff]", "remove=", "replace=staff", "add=-sul"} {
			request("bob", adminPreviewPath, base+url.QueryEscape(bad), 400)
		}
		for _, bad := range []string{"add=staff", "remove=guests", "add=missing"} {
			request("bob", adminPreviewPath, base+bad, 409)
		}
		preview := func(body, after string) string {
			var plan struct{ After, Confirmation string }
			data := request("bob", adminPreviewPath, body, 200)
			if json.Unmarshal([]byte(data), &plan) != nil || plan.After != after || plan.Confirmation == "" {
				t.Fatal(data)
			}
			return body + "&confirmation=" + url.QueryEscape(plan.Confirmation)
		}
		ticket := preview(base+"add=research", "staff,research"+aclSuffix)
		write("lists", "staff\nguests")
		request("bob", adminConfirmPath, ticket, 409)
		write("lists", "staff\nguests\nresearch")
		for _, tc := range []struct{ field, change, after string }{
			{"user_lists", "add=research", "staff,research" + aclSuffix},
			{"user_lists", "remove=staff", "research" + aclSuffix},
			{"user_lists", "remove=research", "NONE" + aclSuffix},
			{"xuser_lists", "add=guests", "guests"},
			{"xuser_lists", "remove=guests", "NONE"},
		} {
			request("bob", adminConfirmPath, preview(acl(tc.field)+tc.change, tc.after), 204)
		}
		if err := store.db.QueryRow("SELECT count(*) FROM ageui_audit WHERE action='configure-queue.confirm' AND result='success' AND prior='xuser_lists=guests' AND subsequent='xuser_lists=NONE'").Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		write("lists", "bad name")
		if strings.Contains(get("bob"), "accessLists") {
			t.Fatal("malformed catalog exposed")
		}
		request("bob", adminPreviewPath, acl("user_lists")+"add=staff", 503)
	})
	t.Run("hostlist", func(t *testing.T) {
		get := func(owner string) string { return request(owner, "/api/queues/config?queue=compute.q", "", 200) }
		if strings.Contains(get("alice"), "hostEntries") || !strings.Contains(get("bob"), `"hostEntries":["@all","@gpu","n1.example.org","n2.example.org","n3.example.org"]`) {
			t.Fatal("host catalog permissions")
		}
		member := func(change string) string {
			return strings.Replace(read(), "seq_no", "hostlist", 1) + url.QueryEscape(change)
		}
		previewHost := func(change, after, host string) string {
			body := member(change)
			var plan queueEdit
			var token struct{ Confirmation string }
			data := request("bob", adminPreviewPath, body, 200)
			if json.Unmarshal([]byte(data), &plan) != nil || json.Unmarshal([]byte(data), &token) != nil || token.Confirmation == "" || plan.After != after || strings.Join(plan.AffectedHosts, ",") != host {
				t.Fatal(data)
			}
			return body + "&confirmation=" + url.QueryEscape(token.Confirmation)
		}
		request("alice", adminPreviewPath, member("remove=@all"), 403)
		for _, bad := range []string{"remove=NONE", "add=global", "add=@@bad", "add=*", "add=a,b", "remove=-sel", "set=@all", "add=a b"} {
			request("bob", adminPreviewPath, member(bad), 400)
		}
		for _, bad := range []string{"add=@all", "remove=@gpu", "add=n1", "add=@unknown"} {
			request("bob", adminPreviewPath, member(bad), 409)
		}
		const empty = `<qhost><host name="n1.example.org"/><host name="n2.example.org"/><host name="n3.example.org"/></qhost>`
		write("hosts", empty)
		ticket := previewHost("add=@gpu", "@all @gpu", "n2.example.org")
		write("gpu", "n1.example.org n3.example.org")
		request("bob", adminConfirmPath, ticket, 409)
		write("gpu", "n1.example.org n2.example.org")
		request("bob", adminConfirmPath, previewHost("add=@gpu", "@all @gpu", "n2.example.org"), 204)
		remove := member("remove=@gpu")
		request("bob", adminPreviewPath, remove, 409)
		const idle = `<qhost><host name="n2.example.org"><queue name="compute.q"><queuevalue name="slots_used">0</queuevalue><queuevalue name="slots_resv">0</queuevalue><queuevalue name="state_string"></queuevalue></queue></host></qhost>`
		write("hosts", idle)
		ticket = previewHost("remove=@gpu", "@all", "n2.example.org")
		write("hosts", strings.Replace(idle, ">0<", ">1<", 1))
		request("bob", adminConfirmPath, ticket, 409)
		for _, busy := range []string{strings.Replace(idle, `resv">0`, `resv">1`, 1), strings.Replace(idle, "</queue>", "<job/></queue>", 1), strings.Replace(idle, "slots_used", "missing", 1),
			strings.Replace(idle, "</host>", "<job/></host>", 1),
			strings.Replace(idle, "slots_resv", "unknown", 1)} {
			write("hosts", busy)
			request("bob", adminPreviewPath, remove, 409)
		}
		write("hosts", idle)
		if _, err := store.db.Exec("INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,'n2.example.org','host','bob','test',1,'[]')", store.cluster); err != nil {
			t.Fatal(err)
		}
		request("bob", adminPreviewPath, remove, 409)
		if _, err := store.db.Exec("DELETE FROM ageui_drain WHERE cluster_id=$1", store.cluster); err != nil {
			t.Fatal(err)
		}
		request("bob", adminConfirmPath, previewHost("remove=@gpu", "@all", "n2.example.org"), 204)
		write("hosts", strings.ReplaceAll(idle, "n2.", "n1."))
		request("bob", adminConfirmPath, previewHost("remove=@all", "NONE", "n1.example.org"), 204)
		write("hosts", empty)
		request("bob", adminConfirmPath, previewHost("add=n2.example.org", "n2.example.org", "n2.example.org"), 204)
	})

}

func TestQueueACLDefaults(t *testing.T) {
	for _, raw := range []string{"", "a,a", "NONE,a", "a,[node=NONE,b]", "a,[host=b],[host=c]", "a,[host=x", "a,[host=x]junk", "a,,b"} {
		if _, _, ok := aclDefaults(raw); ok {
			t.Fatal(raw)
		}
	}
	names, suffix, ok := aclDefaults("one, two, [@group=a, b],[n.example.org=NONE]")
	if !ok || strings.Join(names, ",") != "one,two" || suffix != ", [@group=a, b],[n.example.org=NONE]" {
		t.Fatal(names, suffix, ok)
	}
}

func TestThresholds(t *testing.T) {
	for _, tc := range []struct{ kind, good, bad string }{
		{"TIME", "2:00:59", "1:60:00"}, {"INT", "3", "1.2"}, {"DOUBLE", "1.25", "Inf"}, {"MEMORY", "2.5G", "1GB"},
	} {
		if !validThreshold(tc.kind, tc.good) || validThreshold(tc.kind, tc.bad) {
			t.Fatal(tc)
		}
	}
	for _, bad := range []string{"x=1,x=2", "x=1,[host=x=1", "NONE, [@host=]", "x=1,bad", "x=1,x=2,[@h=NONE]"} {
		if _, _, ok := thresholdDefaults(bad); ok {
			t.Fatal(bad)
		}
	}
}

func TestQueueHostEntries(t *testing.T) {
	for _, raw := range []string{"", "a,,b", "n1 n1", "NONE,n1", "@", "@g.*", "global", "n[1]", "n1,"} {
		if _, ok := hostEntries(raw); ok {
			t.Fatal(raw)
		}
	}
	if !sameHostEntries("n1.example.org, @all", "@all n1.example.org") || sameHostEntries("n1 n2", "n1n2") || sameHostEntries("@all", "NONE") {
		t.Fatal("hostlist read-back")
	}
}
