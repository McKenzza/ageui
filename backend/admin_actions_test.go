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
		a.permissions = &permissionCache{store: s}
		a.shares = s
		defer func() { a.permissions = nil; a.shares = nil }()
		if err := a.permissions.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		ticket := preview()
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
	a.shares, a.auditDays = store, 90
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
	unlock, err := a.lockAdminAction(ctx)
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	defer unlock()
	if release, err := b.lockAdminAction(ctx); err != nil || release != nil {
		t.Fatal("concurrent confirmation", err)
	}
}
