package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestGridRoleLists(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "qconf"), []byte(`#!/bin/sh
case "$1" in
 -sm) printf 'alice\nbob\n';;
 -so) printf 'bob\ncarol\n';;
 *) exit 1;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	g := gridEngine{qstat: filepath.Join(dir, "qstat")}
	ctx := t.Context()
	roles := gridRoles{g.roleList(ctx, "-sm"), g.roleList(ctx, "-so")}
	for name, want := range map[string]string{"alice": "manager", "bob": "manager", "carol": "operator", "Alice": "user", "ali": "user"} {
		if got := roles.role(name); got != want {
			t.Errorf("%s: got %s want %s", name, got, want)
		}
	}
	roles.operators = g.roleList(ctx, "-failed")
	if roles.role("alice") != "manager" || roles.role("carol") != "unknown" {
		t.Fatal("failed operator query")
	}
}

func TestProfileAdminIndependentOfGridRole(t *testing.T) {
	a := &application{adminUsers: map[string]bool{"alice": true, "bob": true}}
	a.roles.Store(&gridRoles{managers: map[string]bool{"carol": true}, operators: map[string]bool{"bob": true}})
	check := func(user, role string, admin bool) {
		t.Helper()
		for _, token := range []string{"ldap.test", "oidc.test"} {
			w := httptest.NewRecorder()
			a.serveProfile(w, httptest.NewRequest("GET", "/api/profile?ageuiAdmin=true", nil), user, token)
			var profile struct {
				Role       string
				AgeUIAdmin *bool
			}
			if err := json.Unmarshal(w.Body.Bytes(), &profile); err != nil || w.Code != 200 || profile.Role != role || profile.AgeUIAdmin == nil || *profile.AgeUIAdmin != admin {
				t.Fatalf("%s: %s", user, w.Body.String())
			}
		}
	}
	check("alice", "user", true)
	check("Alice", "user", false)
	check("bob", "operator", true)
	check("carol", "manager", false)
	a.roles.Store(nil)
	check("alice", "unknown", true)
}
