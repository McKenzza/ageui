package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
)

func TestAppRolesSQLite(t *testing.T) {
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/test.sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	a := application{shares: s, adminUsers: map[string]bool{"alice": true}}
	if got, err := a.appRoles(t.Context(), "alice"); err != nil || !slices.Equal(got, []string{"administrator"}) {
		t.Fatal(got, err)
	}
}

func TestAppRolesPostgres(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	cluster := fmt.Sprintf("roles-%d", time.Now().UnixNano())
	open := func(id string) *application {
		s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: id})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.db.Close() })
		return &application{shares: s}
	}
	a, b := open(cluster), open(cluster)
	done := make(chan error, 2)
	for _, app := range []*application{a, b} {
		go func() { done <- app.shares.initAppRoles(ctx) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	db := a.shares.db
	defer db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1", cluster)
	grant := func(role string) error {
		_, err := db.ExecContext(ctx, `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by)
			VALUES ($1,'alice',$2,'test')`, cluster, role)
		return err
	}
	var catalog string
	if err := db.QueryRowContext(ctx, "SELECT string_agg(name, ',' ORDER BY name) FROM ageui_roles").Scan(&catalog); err != nil || catalog != "administrator,user" {
		t.Fatal(catalog, err)
	}
	for _, role := range []string{"administrator", "user"} {
		if err := grant(role); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"manager", "operator", "viewer", "analyst", "auditor", "invalid", "administrator"} {
		if grant(role) == nil {
			t.Fatal("unexpected grant", role)
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by,granted_at,expires_at)
		VALUES ($1,'expired','administrator','test',now()-interval '2 days',now()-interval '1 day')`, cluster)
	if err != nil {
		t.Fatal(err)
	}
	check := func(app *application, user string, want ...string) {
		t.Helper()
		got, err := app.appRoles(ctx, user)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: got %v want %v: %v", user, got, want, err)
		}
	}
	a.adminUsers = map[string]bool{"alice": true}
	check(a, "alice", "administrator", "user")
	check(b, "Alice")
	check(b, "expired")
	check(open(cluster+"-other"), "alice")
	if err := b.shares.initAppRoles(ctx); err != nil {
		t.Fatal(err)
	}
	profile := func(app *application) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		app.serveProfile(w, httptest.NewRequest("GET", "/api/profile", nil), "alice", "ldap.test")
		return w
	}
	checkAdmin := func(want bool) {
		t.Helper()
		if got, err := b.permitted(ctx, "alice", adminOpen); err != nil || got != want {
			t.Fatalf("admin permission: got %v, %v; want %v", got, err, want)
		}
	}
	checkAdmin(true)
	w := profile(b)
	var p struct {
		AgeUIAdmin bool
		AgeUIRoles []string
		Role       string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 200 || !p.AgeUIAdmin || p.Role != "unknown" || !slices.Equal(p.AgeUIRoles, []string{"administrator", "user"}) {
		t.Fatalf("profile: %s", w.Body.String())
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1 AND role='administrator'", cluster); err != nil {
		t.Fatal(err)
	}
	checkAdmin(false)
	check(b, "alice", "user")
	check(a, "alice", "administrator", "user")
	b.adminUsers = a.adminUsers
	b.shares.db.Close()
	w = httptest.NewRecorder()
	if b.requirePermission(w, httptest.NewRequest("GET", "/", nil), "alice", adminOpen) || w.Code != 503 {
		t.Fatalf("admin permission lookup failure: %d", w.Code)
	}
	if ok, err := b.permitted(ctx, "alice", jobsReadOwn); !ok || err != nil {
		t.Fatal("personal permission should not query PostgreSQL", err)
	}
	if w := profile(b); w.Code != 503 {
		t.Fatalf("unavailable roles: %d", w.Code)
	}
}
