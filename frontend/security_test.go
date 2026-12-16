package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeaders(t *testing.T) {
	for _, tc := range []struct {
		url     string
		enabled bool
		status  int
		want    string
	}{
		{"http://example.org/", true, 200, ""},
		{"https://example.org/", false, 200, ""},
		{"https://example.org/errors/404", true, 404, "max-age=31536000"},
		{"https://example.org/api/jobs", true, 502, "max-age=31536000"},
	} {
		r := httptest.NewRequest("GET", tc.url, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status) }), tc.enabled).ServeHTTP(w, r)
		resp := w.Result()
		resp.Body.Close()
		for name, want := range map[string]string{
			"Strict-Transport-Security": tc.want,
			"Permissions-Policy":        "camera=(), microphone=(), geolocation=()",
			"Referrer-Policy":           "no-referrer",
			"X-Frame-Options":           "DENY",
			"X-Content-Type-Options":    "nosniff",
			"Content-Security-Policy":   "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'",
		} {
			if got := resp.Header.Get(name); got != want {
				t.Errorf("%s %s = %q, want %q", tc.url, name, got, want)
			}
		}
	}
}

func TestHSTSConfiguration(t *testing.T) {
	parse := func(args ...string) (frontendConfig, error) {
		return parseFrontendConfig(flag.NewFlagSet("frontend", flag.ContinueOnError), args)
	}
	t.Setenv("AGEUI_TLS_ENABLE", "true")
	t.Setenv("AGEUI_TLS_CERT_FILE", "cert.pem")
	t.Setenv("AGEUI_TLS_KEY_FILE", "key.pem")
	t.Setenv("AGEUI_ACCESS_URL", "")
	t.Setenv("AGEUI_HSTS_ENABLE", "")
	if cfg, err := parse(); err != nil || cfg.hstsEnabled {
		t.Fatalf("expected HSTS off by default, error %v", err)
	}
	if _, err := parse("--tls-enable=false", "--hsts-enable"); err == nil {
		t.Fatal("accepted HSTS over HTTP")
	}
	t.Setenv("AGEUI_HSTS_ENABLE", "invalid")
	if _, err := parse(); err == nil {
		t.Fatal("accepted invalid HSTS setting")
	}
	if cfg, err := parse("--hsts-enable"); err != nil || !cfg.hstsEnabled {
		t.Fatalf("expected flag override, error %v", err)
	}
}
