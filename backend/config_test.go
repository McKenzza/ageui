package main

import (
	"flag"
	"slices"
	"testing"

	"ageui/internal/weborigin"
)

func TestNodeExtraComplexesConfiguration(t *testing.T) {
	t.Setenv("AGEUI_NODE_EXTRA_COMPLEXES", "gpu, license_eda, gpu, cpu")
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"gpu", "license_eda"}},
		{[]string{"--node-extra-complexes=versionOS"}, []string{"versionOS"}},
		{[]string{"--node-extra-complexes="}, nil},
	} {
		cfg, err := parse(tc.args...)
		if err != nil || !slices.Equal(cfg.nodeExtraComplexes, tc.want) {
			t.Fatalf("unexpected extra resources %v: %v", cfg.nodeExtraComplexes, err)
		}
	}
	if _, err := parse("--node-extra-complexes=-help"); err == nil {
		t.Fatal("accepted a qhost option as a resource name")
	}
}

func TestLDAPTLSConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		args      []string
		want      bool
	}{
		{name: "default enables TLS", want: true},
		{name: "environment disables TLS", env: "false"},
		{name: "flag disables TLS", env: "true", args: []string{"--use-tls=false"}},
		{name: "flag enables TLS", env: "false", args: []string{"--use-tls"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGEUI_USETLS", tc.env)
			cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), tc.args)
			if err != nil || cfg.useTLS != tc.want {
				t.Fatalf("got TLS enabled = %t (%v), want %t", cfg.useTLS, err, tc.want)
			}
		})
	}
}

func TestLogLevelConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, env, flag, want string
	}{
		{"default", "", "", "INFO"},
		{"environment", "debug", "", "DEBUG"},
		{"flag overrides invalid environment", "quiet", "warn", "WARN"},
		{"only errors", "ERROR", "", "ERROR"},
		{"invalid level", "quiet", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGEUI_LOG_LEVEL", tc.env)
			var args []string
			if tc.flag != "" {
				args = []string{"--log-level=" + tc.flag}
			}
			cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid log level accepted")
				}
			} else if err != nil || cfg.logLevel.String() != tc.want {
				t.Fatalf("got level %s, error %v, want %s", cfg.logLevel, err, tc.want)
			}
		})
	}
}

func TestBrowserOriginConfiguration(t *testing.T) {
	t.Setenv("AGEUI_ACCESS_URL", "https://ageui.example.org")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "https://ageui.example.org"},
		{[]string{"--access-url=https://new.example.org"}, "https://new.example.org"},
	} {
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), tc.args)
		if err != nil || cfg.accessURL != tc.want {
			t.Fatalf("access URL=%q (%v), want %q", cfg.accessURL, err, tc.want)
		}
	}
	t.Setenv("AGEUI_ACCESS_URL", "")
	cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), nil)
	if err != nil || cfg.accessURL != localOrigin {
		t.Fatalf("default access URL=%q (%v), want %q", cfg.accessURL, err, localOrigin)
	}
}

func TestValidateBrowserOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin          string
		secure, invalid bool
	}{
		{localOrigin, false, false},
		{"http://192.0.2.10:8000", false, false},
		{"http://[2001:db8::1]:8000", false, false},
		{"https://ageui.example.org", true, false},
		{"http://ageui.example.org/", false, true},
		{"https://ageui.example.org/app", false, true},
		{"http://ageui.example.org?query", false, true},
		{"http://ageui.example.org#fragment", false, true},
		{"http://user@ageui.example.org", false, true},
		{"ftp://ageui.example.org", false, true},
		{"http://", false, true},
		{"http://ageui.example.org:bad", false, true},
	} {
		t.Run(tc.origin, func(t *testing.T) {
			_, secure, err := weborigin.Parse(tc.origin)
			if (err != nil) != tc.invalid || secure != tc.secure {
				t.Fatalf("secure=%v, error=%v", secure, err)
			}
		})
	}
}

func TestHAConfiguration(t *testing.T) {
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	t.Setenv("AGEUI_DB_DRIVER", "none")
	t.Setenv("AGEUI_METRICS_WRITE", "false")
	t.Setenv("AGEUI_DB_POSTGRES_DSN", "host=localhost dbname=test")
	t.Setenv("AGEUI_DB_POSTGRES_DSN_FILE", "")
	t.Setenv("AGEUI_HA_ENABLE", "true")
	if _, err := parse(); err == nil {
		t.Fatal("HA without PostgreSQL")
	}
	if _, err := parse("--db-driver=sqlite", "--db-sqlite-path=test.sqlite"); err == nil {
		t.Fatal("HA with SQLite")
	}
	if cfg, err := parse("--db-driver=postgres"); err != nil || !cfg.haEnabled {
		t.Fatal("HA with Postgres", err)
	}
	t.Setenv("AGEUI_HA_ENABLE", "bad")
	if _, err := parse(); err == nil {
		t.Fatal("invalid HA environment accepted")
	}
	if cfg, err := parse("--ha-enable=false"); err != nil || cfg.haEnabled {
		t.Fatal("flag override", err)
	}
}

func TestJobsVisibility(t *testing.T) {
	for _, tc := range []struct{ env, flag, want string }{
		{"", "", "own"}, {"all", "", "all"}, {"all", "own", "own"}, {"own", "all", "all"}, {"bad", "", ""},
	} {
		t.Setenv("AGEUI_JOBS_VISIBILITY", tc.env)
		var args []string
		if tc.flag != "" {
			args = []string{"--jobs-visibility=" + tc.flag}
		}
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		if (tc.want == "") != (err != nil) || err == nil && cfg.jobsVisibility != tc.want {
			t.Fatal(tc, cfg.jobsVisibility, err)
		}
	}
}

func TestAdminUsers(t *testing.T) {
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	t.Setenv("AGEUI_ADMIN_USERS", "alice, Bob,alice")
	if cfg, err := parse(); err != nil || len(cfg.adminUsers) != 2 || !cfg.adminUsers["alice"] || !cfg.adminUsers["Bob"] || cfg.adminUsers["bob"] {
		t.Fatal(cfg.adminUsers, err)
	}
	if cfg, err := parse("--admin-users="); err != nil || len(cfg.adminUsers) != 0 {
		t.Fatal("explicit empty list must disable admin users", err)
	}
	for _, value := range []string{"*", "alice,,bob", "alice@example.org", "alice bob"} {
		if _, err := parse("--admin-users=" + value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}
