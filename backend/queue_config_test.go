package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ageui/internal/gridengine"
)

func TestQueueConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "qconf")
	script := `#!/bin/sh
case "$1" in
 -sm) echo bob;;
 -so) if [ -f "$0.revoked" ]; then echo bob; else echo alice; fi;;
 -sq) [ "$#" = 2 ] || exit 1
 case "$2" in
 compute.q) ;;
 revoke.q) touch "$0.revoked";;
 *) exit 1;;
 esac
 echo "qname $2"
 cat <<'END'
hostlist @compute
slots 8,\
      [@gpu=16],[n1.example.org=32]
user_lists research
prolog /opt/bin/start --flag #literal
END
 ;;
 *) exit 1;;
esac`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a := application{}
	a.roles.Store(&gridRoles{operators: map[string]bool{"alice": true}})
	for _, user := range []string{"alice", "eve"} {
		a.sessions.start(user, user, time.Now().Add(time.Hour))
	}
	get := func(user, query string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/queues/config?"+query, nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: user})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want || want != 200 && strings.Contains(w.Body.String(), "research") {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	const query = "queue=compute.q"
	get("alice", query, 403)
	a.admin = &adminActions{engine: &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"PATH=/usr/bin:/bin"}}}
	get("missing", query, 401)
	get("eve", query, 403)
	for _, q := range []string{"queue=*", "queue=-help", "queue=x@y", query + "&queue=a", query + "&flag=x", ""} {
		get("alice", q, 400)
	}
	get("alice", "queue=missing", 503)
	var result struct {
		Queue    string
		Settings []queueSetting
	}
	if err := json.Unmarshal([]byte(get("alice", query, 200)), &result); err != nil || result.Queue != "compute.q" || len(result.Settings) != 5 || result.Settings[2].Value != "8, [@gpu=16],[n1.example.org=32]" || result.Settings[4].Value != "/opt/bin/start --flag #literal" {
		t.Fatal(result, err)
	}
	get("alice", "queue=revoke.q", 403)
}

func TestQueueConfigInvalid(t *testing.T) {
	const base = "qname q\nhostlist @all\n"
	for _, s := range []string{"", "qname other\nhostlist @all", base + "slots 8\\", base + "qname q", base + "bad", base + "value \xff"} {
		if _, err := gridengine.ParseQueueConfig("q", s); err == nil {
			t.Fatal(s)
		}
	}
	var buf configOutput
	if _, err := buf.Write(make([]byte, 1<<20+1)); err == nil {
		t.Fatal("unbounded output")
	}
}
