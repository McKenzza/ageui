package gridengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverAndRun(t *testing.T) {
	root := t.TempDir()
	script := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script("util/arch", "echo fixture")
	script("bin/fixture/qstat", `printf '%s' "$SGE_ROOT/$SGE_CELL/$LC_ALL/$1"`)
	clients, err := Discover(t.Context(), root, "test")
	if err != nil {
		t.Fatal(err)
	}
	want := root + "/test/C/a b"
	got, err := clients.LimitedOutput(t.Context(), len(want), "qstat", "a b")
	if err != nil || string(got) != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if data, err := clients.LimitedOutput(t.Context(), len(want)-1, "qstat", "a b"); err == nil || len(data) >= len(want) {
		t.Fatalf("limit ignored: %q, %v", data, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := clients.LimitedOutput(ctx, 100, "qstat"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	script("util/arch", "echo ../outside")
	if _, err := Discover(t.Context(), root, "test"); err == nil {
		t.Fatal("accepted invalid architecture")
	}
}

func TestSlotsReleaseOnError(t *testing.T) {
	slots := make(Slots, 1)
	failure := errors.New("failed")
	if err := slots.Run(t.Context(), func() error { return failure }); err != failure || len(slots) != 0 {
		t.Fatalf("err=%v slots=%d", err, len(slots))
	}
}

func TestQconfEmptyLists(t *testing.T) {
	dir := t.TempDir()
	clients := Installation{Bin: dir}
	for _, tc := range []struct {
		option, diagnostic string
		empty              bool
	}{
		{"-sql", "no cqueue list defined", true},
		{"-shgrpl", "no host group list defined", true},
		{"-so", "no operator defined", true},
		{"-so", "no operator defined: permission denied", false},
		{"-sm", "no operator defined", false},
		{"-so", "unable to contact qmaster", false},
		{"-d", "no operator defined", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "qconf"), []byte("#!/bin/sh\necho '"+tc.diagnostic+"' >&2\nexit 1\n"), 0755); err != nil {
			t.Fatal(err)
		}
		data, err := clients.QconfList(t.Context(), 4096, tc.option)
		if (err == nil) != tc.empty || len(data) != 0 {
			t.Errorf("%+v output=%q err=%v", tc, data, err)
		}
	}
}
