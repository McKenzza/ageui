package monitoring

import (
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ageui/internal/logging"
)

func TestConfig(t *testing.T) {
	parse := func(args ...string) (Config, error) {
		var c Config
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		c.Register(fs, "127.0.0.1:9091")
		if err := fs.Parse(args); err != nil {
			return c, err
		}
		err := c.Resolve(fs)
		return c, err
	}
	t.Setenv("AGEUI_PROMETHEUS_ENABLE", "")
	t.Setenv("AGEUI_PROMETHEUS_LISTEN", "")
	if c, err := parse(); err != nil || c.Enabled || c.Listen != "127.0.0.1:9091" {
		t.Fatal(c, err)
	}
	t.Setenv("AGEUI_PROMETHEUS_ENABLE", "true")
	t.Setenv("AGEUI_PROMETHEUS_LISTEN", ":9393")
	if c, err := parse(); err != nil || !c.Enabled || c.Listen != ":9393" {
		t.Fatal(c, err)
	}
	t.Setenv("AGEUI_PROMETHEUS_ENABLE", "invalid")
	if _, err := parse(); err == nil {
		t.Fatal("invalid flag accepted")
	}
	if c, err := parse("--prometheus-enable=false", "--prometheus-listen=:9999"); err != nil || c.Enabled || c.Listen != ":9999" {
		t.Fatal(c, err)
	}
	if _, err := parse("--prometheus-enable", "--prometheus-listen="); err == nil {
		t.Fatal("empty listener accepted")
	}
}

func TestHTTPMetrics(t *testing.T) {
	m := New("frontend", "test", nil)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := logging.AccessObserved(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte("test"))
	}), false, m)
	for _, path := range []string{"/api/jobs/secret-id", "/api/jobs/secret-id/actions", "/api/jobs/history/secret-id", "/secret-path", "/api/jobs?token=secret-query"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	m.ProxyError()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	data := w.Body.String()
	if w.Code != 200 || strings.Contains(data, "secret-") {
		t.Fatal("invalid or sensitive response")
	}
	for _, line := range []string{"go_goroutines ", "ageui_build_info{", "ageui_http_rate_limited_total 5", "ageui_proxy_errors_total 1", "ageui_http_requests_in_flight 0", `ageui_http_requests_total{method="GET",route="/api/jobs/{id}/actions",status="429"} 1`, `ageui_http_response_bytes_total{method="GET",route="/api/jobs/history/{id}"} 4`, `ageui_http_request_duration_seconds_count{method="GET",route="/api/jobs"} 1`} {
		if !strings.Contains(data, line) {
			t.Errorf("missing %s", line)
		}
	}
}
