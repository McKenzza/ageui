// Package monitoring serves a private Prometheus registry on a dedicated listener.
package monitoring

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Config struct {
	Enabled bool
	Listen  string
}

func (c *Config) Register(flags *flag.FlagSet, defaultAddr string) {
	flags.BoolVar(&c.Enabled, "prometheus-enable", false, "Expose Prometheus metrics on a dedicated HTTP port")
	flags.StringVar(&c.Listen, "prometheus-listen", cmp.Or(os.Getenv("AGEUI_PROMETHEUS_LISTEN"), defaultAddr), "Prometheus listen address")
}

func (c *Config) Resolve(flags *flag.FlagSet) error {
	explicit := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "prometheus-enable" {
			explicit = true
		}
	})
	if value := os.Getenv("AGEUI_PROMETHEUS_ENABLE"); value != "" && !explicit {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New("AGEUI_PROMETHEUS_ENABLE must be a boolean")
		}
		c.Enabled = enabled
	}
	if c.Enabled && c.Listen == "" {
		return errors.New("--prometheus-listen must not be empty")
	}
	return nil
}

type Metrics struct {
	Registry        *prometheus.Registry
	requests, bytes *prometheus.CounterVec
	duration        *prometheus.HistogramVec
	active          prometheus.Gauge
	limited         prometheus.Counter
	proxyErrors     prometheus.Counter
}

var started = time.Now()

func New(component, version string, ready func() bool) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	f := promauto.With(reg)
	f.NewGauge(prometheus.GaugeOpts{Name: "ageui_build_info", Help: "Running AgeUI build.", ConstLabels: prometheus.Labels{"component": component, "version": version, "go_version": runtime.Version()}}).Set(1)
	f.NewGauge(prometheus.GaugeOpts{Name: "ageui_start_time_seconds", Help: "Process start as Unix time."}).Set(float64(started.Unix()))
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_ready", Help: "Whether this instance is ready for requests."}, func() float64 {
		if ready == nil || ready() {
			return 1
		}
		return 0
	})
	m := &Metrics{Registry: reg,
		requests: f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_http_requests_total", Help: "HTTP responses by method, route and status."}, []string{"method", "route", "status"}),
		bytes:    f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_http_response_bytes_total", Help: "HTTP response body bytes."}, []string{"method", "route"}),
		duration: f.NewHistogramVec(prometheus.HistogramOpts{Name: "ageui_http_request_duration_seconds", Help: "Time to serve HTTP requests.", Buckets: []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 15, 20, 30}}, []string{"method", "route"}),
		active:   f.NewGauge(prometheus.GaugeOpts{Name: "ageui_http_requests_in_flight", Help: "HTTP requests currently being served."}),
		limited:  f.NewCounter(prometheus.CounterOpts{Name: "ageui_http_rate_limited_total", Help: "HTTP responses with status 429."}),
	}
	if component == "frontend" {
		m.proxyErrors = f.NewCounter(prometheus.CounterOpts{Name: "ageui_proxy_errors_total", Help: "Requests the frontend could not proxy to the API."})
	}
	return m
}

func (m *Metrics) ProxyError() {
	if m != nil && m.proxyErrors != nil {
		m.proxyErrors.Inc()
	}
}

// Never use a raw request path, query string or arbitrary HTTP verb as a label.
func route(path string) string {
	switch path {
	case "/", "/healthz", "/login", "/s", "/changelog", "/docs/api",
		"/api/job-watches", "/api/notifications", "/api/profile", "/api/profile/sessions", "/api/profile/email/test", "/api/profile/email/status", "/api/auth/status", "/api/auth/config", "/api/auth/oidc/login", "/api/auth/oidc/callback", "/api/auth/oidc/backchannel-logout",
		"/api/healthz", "/api/readyz", "/api/login", "/api/logout", "/api/events", "/api/search",
		"/api/jobs", "/api/jobs/refresh", "/api/jobs/history", "/api/jobs/history/import", "/api/jobs/history/report",
		"/api/queues", "/api/queues/usage", "/api/queues/hosts", "/api/nodes", "/api/nodes/status", "/api/nodes/topology",
		"/api/metrics/history", "/api/job-shares", "/api/job-shares/resolve":
		return path
	}
	if strings.HasPrefix(path, "/api/jobs/history/") {
		return "/api/jobs/history/{id}"
	}
	if strings.HasPrefix(path, "/api/jobs/") {
		if strings.HasSuffix(path, "/actions") {
			return "/api/jobs/{id}/actions"
		}
		return "/api/jobs/{id}"
	}
	if strings.HasPrefix(path, "/api/") {
		return "other_api"
	}
	return "static_or_other"
}

func (m *Metrics) Begin(r *http.Request) func(int, int, time.Duration) {
	m.active.Inc()
	method := r.Method
	switch method {
	case "GET", "HEAD", "POST", "DELETE", "OPTIONS", "PUT", "PATCH":
	default:
		method = "OTHER"
	}
	path := route(r.URL.Path)
	return func(status, size int, d time.Duration) {
		m.active.Dec()
		m.requests.WithLabelValues(method, path, strconv.Itoa(status)).Inc()
		m.bytes.WithLabelValues(method, path).Add(float64(size))
		m.duration.WithLabelValues(method, path).Observe(d.Seconds())
		if status == http.StatusTooManyRequests {
			m.limited.Inc()
		}
	}
}

func (m *Metrics) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{MaxRequestsInFlight: 4, Timeout: 8 * time.Second}))
	return mux
}

func (m *Metrics) Start(addr string, logger *slog.Logger) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("prometheus listener: %w", err)
	}
	server := &http.Server{Handler: m.Handler(), ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	logger.Info("prometheus_listening", "address", listener.Addr().String())
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("prometheus_stopped", "error", err)
		}
	}()
	return nil
}

// ObserveTLS records the certificate actually served, even if the files change later.
func (m *Metrics) ObserveTLS(cert *tls.Certificate) {
	f := promauto.With(m.Registry)
	enabled := f.NewGauge(prometheus.GaugeOpts{Name: "ageui_tls_enabled", Help: "Whether the main HTTP listener uses TLS."})
	if cert == nil {
		return
	}
	enabled.Set(1)
	leaf := cert.Leaf
	if leaf == nil {
		leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	if leaf != nil {
		f.NewGauge(prometheus.GaugeOpts{Name: "ageui_tls_certificate_expiry_timestamp_seconds", Help: "Expiry of the loaded server leaf certificate as Unix time."}).Set(float64(leaf.NotAfter.Unix()))
	}
}
