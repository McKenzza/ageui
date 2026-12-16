package main

import (
	"flag"
	"testing"
)

func TestFrontendTLSConfiguration(t *testing.T) {
	t.Setenv("AGEUI_FRONTEND_LISTEN", "")
	t.Setenv("AGEUI_BACKEND_URL", "")
	t.Setenv("AGEUI_LOG_LEVEL", "")
	t.Setenv("AGEUI_TLS_ENABLE", "")
	t.Setenv("AGEUI_TLS_ADDRESS", "")
	t.Setenv("AGEUI_TLS_CERT_FILE", "")
	t.Setenv("AGEUI_TLS_KEY_FILE", "")
	t.Setenv("AGEUI_ACCESS_URL", "")
	parse := func(args ...string) (frontendConfig, error) {
		return parseFrontendConfig(flag.NewFlagSet("frontend", flag.ContinueOnError), args)
	}

	cfg, err := parse()
	if err != nil || cfg.tlsEnabled || cfg.listen != "127.0.0.1:8000" {
		t.Fatalf("unexpected default frontend configuration: %+v (%v)", cfg, err)
	}
	t.Setenv("AGEUI_TLS_ENABLE", "true")
	if _, err := parse(); err == nil {
		t.Fatal("enabled HTTPS without a certificate and key")
	}

	t.Setenv("AGEUI_TLS_CERT_FILE", "/cert.pem")
	t.Setenv("AGEUI_TLS_KEY_FILE", "/key.pem")
	t.Setenv("AGEUI_ACCESS_URL", "https://AGEUI.example.org:443")
	cfg, err = parse()
	if err != nil || !cfg.tlsEnabled || cfg.listen != ":443" || cfg.accessURL != "https://ageui.example.org" {
		t.Fatalf("unexpected HTTPS configuration: %+v (%v)", cfg, err)
	}
	if _, err := parse("--access-url=http://ageui.example.org"); err == nil {
		t.Fatal("accepted an HTTP access URL with frontend TLS enabled")
	}

	t.Setenv("AGEUI_TLS_ADDRESS", ":9443")
	cfg, err = parse("--tls-address=127.0.0.1:8443", "--tls-cert-file=/new-cert.pem", "--tls-key-file=/new-key.pem",
		"--access-url=https://ageui.example.org:8443")
	if err != nil || cfg.listen != "127.0.0.1:8443" || cfg.tlsCertFile != "/new-cert.pem" ||
		cfg.tlsKeyFile != "/new-key.pem" || cfg.accessURL != "https://ageui.example.org:8443" {
		t.Fatalf("unexpected HTTPS flag overrides: %+v (%v)", cfg, err)
	}

	t.Setenv("AGEUI_TLS_ENABLE", "invalid")
	if _, err := parse(); err == nil {
		t.Fatal("accepted an invalid TLS toggle")
	}
	cfg, err = parse("--tls-enable=false", "--listen=:8080")
	if err != nil || cfg.tlsEnabled || cfg.listen != ":8080" {
		t.Fatalf("unexpected HTTP flag override: %+v (%v)", cfg, err)
	}
}

func TestBackendCARequiresHTTPS(t *testing.T) {
	t.Setenv("AGEUI_BACKEND_CA_FILE", "internal.pem")
	for _, scheme := range []string{"http", "https"} {
		cfg, err := parseFrontendConfig(flag.NewFlagSet("frontend", flag.ContinueOnError), []string{"--backend-url=" + scheme + "://backend.example"})
		if scheme == "http" && err == nil || scheme == "https" && (err != nil || cfg.backendCAFile != "internal.pem") {
			t.Fatal(scheme, err)
		}
	}
}
