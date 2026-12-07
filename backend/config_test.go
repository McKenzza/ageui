package main

import (
	"flag"
	"testing"
)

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
