package main

import (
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
