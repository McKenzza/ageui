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
