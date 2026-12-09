package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestMetricsConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(path, []byte("postgres://file@localhost/ageui\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGEUI_DB_DRIVER", "postgres")
	t.Setenv("AGEUI_DB_POSTGRES_DSN", "postgres://env@localhost/ageui")
	t.Setenv("AGEUI_DB_POSTGRES_DSN_FILE", path)
	t.Setenv("AGEUI_METRICS_WRITE", "true")
	t.Setenv("AGEUI_METRICS_RETENTION", "invalid")
	t.Setenv("AGEUI_METRICS_CLUSTER_ID", "")
	parse := func(args ...string) (metricsConfig, error) {
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		return cfg.metrics, err
	}
	cfg, err := parse("--db-postgres-dsn-file="+path, "--metrics-write=false", "--metrics-retention=72h", "--sge-cell=compute")
	if err != nil || cfg.postgresDSN != "postgres://file@localhost/ageui" || cfg.write || cfg.retention != 72*time.Hour || cfg.clusterID != "compute" {
		t.Fatalf("unexpected metrics configuration (driver=%s write=%t retention=%s cluster=%s): %v", cfg.driver, cfg.write, cfg.retention, cfg.clusterID, err)
	}
	if _, err := parse("--metrics-retention=72h"); err == nil {
		t.Fatal("accepted both DSN environment variables")
	}
	if _, err := parse("--metrics-retention=72h", "--db-postgres-dsn=unused", "--db-postgres-dsn-file="+path); err == nil {
		t.Fatal("accepted both DSN flags")
	}
	cfg, err = parse("--db-driver=none", "--metrics-write=false", "--metrics-retention=72h")
	if err != nil || cfg.driver != "none" {
		t.Fatalf("could not disable database with flags: %v", err)
	}
}

func TestPostgresConnectionFromEnvironment(t *testing.T) {
	const password = ` p@ss:'\&?=word `
	for name, value := range map[string]string{
		"AGEUI_DB_DRIVER":            "postgres",
		"AGEUI_DB_POSTGRES_DSN":      "",
		"AGEUI_DB_POSTGRES_DSN_FILE": "",
		"AGEUI_DB_POSTGRES_HOST":     "2001:db8::10",
		"AGEUI_DB_POSTGRES_PORT":     "",
		"AGEUI_DB_POSTGRES_DBNAME":   "metrics db",
		"AGEUI_DB_POSTGRES_USER":     "metrics'user",
		"AGEUI_DB_POSTGRES_PASSWORD": password,
		"AGEUI_DB_POSTGRES_SSLMODE":  "",
		"AGEUI_METRICS_WRITE":        "",
		"AGEUI_METRICS_RETENTION":    "",
	} {
		t.Setenv(name, value)
	}
	parse := func(args ...string) (metricsConfig, error) {
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		return cfg.metrics, err
	}
	checkConnection := func(t *testing.T, wantPort uint16, wantSSL pq.SSLMode) {
		t.Helper()
		cfg, err := parse()
		if err != nil {
			t.Fatal(err)
		}
		connection, err := pq.NewConfig(cfg.postgresDSN)
		if err != nil {
			t.Fatal("PostgreSQL driver rejected the generated DSN")
		}
		if connection.Host != "2001:db8::10" || connection.Database != "metrics db" ||
			connection.User != "metrics'user" || connection.Port != wantPort || connection.SSLMode != wantSSL {
			t.Fatal("PostgreSQL driver received unexpected connection settings")
		}
		if connection.Password != password {
			t.Fatal("PostgreSQL driver received an altered password")
		}
	}
	checkConnection(t, 5432, "require")
	t.Setenv("AGEUI_DB_POSTGRES_PORT", "15432")
	t.Setenv("AGEUI_DB_POSTGRES_SSLMODE", "verify-full")
	checkConnection(t, 15432, "verify-full")

	t.Setenv("AGEUI_DB_POSTGRES_PORT", "65536")
	if _, err := parse(); err == nil || !strings.Contains(err.Error(), "AGEUI_DB_POSTGRES_PORT") {
		t.Fatal("expected invalid port error")
	}
	t.Setenv("AGEUI_DB_POSTGRES_DSN", "host=dsn.example.org dbname=other")
	if cfg, err := parse(); err != nil || cfg.postgresDSN != "host=dsn.example.org dbname=other" {
		t.Fatal("the DSN environment variable must override connection fields")
	}
	if cfg, err := parse("--db-postgres-dsn=host=flag.example.org"); err != nil || cfg.postgresDSN != "host=flag.example.org" {
		t.Fatal("the DSN flag must override the DSN environment variable")
	}
}

func TestMetricsStore(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		testMetricsStore(t, metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(t.TempDir(), "queue metrics #1.sqlite")})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("AGEUI_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set AGEUI_TEST_POSTGRES_DSN to run against a test database")
		}
		testMetricsStore(t, metricsConfig{driver: "postgres", postgresDSN: dsn})
	})
}

func testMetricsStore(t *testing.T, cfg metricsConfig) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Minute)
	cfg.clusterID = fmt.Sprintf("test-%d", time.Now().UnixNano())
	cfg.write, cfg.retention = true, 24*time.Hour
	writer, err := openMetrics(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer writer.db.Close()
		if writer.schemaReady {
			ctx, cancel := context.WithTimeout(context.Background(), metricsTimeout)
			defer cancel()
			_, err := writer.db.ExecContext(ctx, "DELETE FROM ageui_metric_samples WHERE cluster_id IN ($1, $2)", cfg.clusterID, cfg.clusterID+"-other")
			if err != nil {
				t.Error(err)
			}
		}
	})
	cfg.write = false
	reader, err := openMetrics(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	add := func(store *metricsStore, at time.Time, used int) {
		t.Helper()
		rows := []metricRow[queueMetric]{{name: "compute.q", data: queueMetric{queueSlots: queueSlots{Used: used, Total: 24}}}}
		if err := writeMetrics(ctx, store, queueMetricKind, at, rows); err != nil {
			t.Fatal(err)
		}
	}
	add(writer, now, 12)
	add(writer, now.Add(30*time.Second), 99)
	add(writer, now.Add(-time.Hour), 6)
	add(writer, now.Add(-48*time.Hour), 2)
	other := &metricsStore{db: writer.db, cfg: writer.cfg, schemaReady: true}
	other.cfg.clusterID += "-other"
	add(other, now.Add(-48*time.Hour), 3)
	if err := writer.expire(ctx, now); err != nil {
		t.Fatal(err)
	}
	samples, err := reader.history(ctx, queueMetricKind, "compute.q", 0, now.Unix()+1)
	if err != nil || len(samples) != 2 || samples[0].SampledAt != now.Add(-time.Hour).Unix() ||
		samples[1].SampledAt != now.Unix() || !strings.Contains(string(samples[1].Data), `"used_slots":12`) {
		t.Fatalf("unexpected samples %v: %v", samples, err)
	}
	before, err := reader.history(ctx, queueMetricKind, "compute.q", 0, now.Unix())
	if err != nil || len(before) != 1 {
		t.Fatalf("upper endpoint must exclude the sample: %v (%v)", before, err)
	}
	otherSamples, err := other.history(ctx, queueMetricKind, "compute.q", 0, now.Unix()+1)
	if err != nil || len(otherSamples) != 1 {
		t.Fatalf("retention modified another cluster's data: %v (%v)", otherSamples, err)
	}
}

func TestMetricsHistoryRoute(t *testing.T) {
	app := &application{}
	app.sessions.start("token", "alice", time.Now().Add(time.Hour))
	get := func(path string, signIn bool, want int, code string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if signIn {
			request.AddCookie(app.cookie("token", 0))
		}
		response := httptest.NewRecorder()
		app.ServeHTTP(response, request)
		if response.Code != want || !strings.Contains(response.Body.String(), code) {
			t.Errorf("got %d %s, expected %d %s", response.Code, response.Body, want, code)
		}
	}
	const history = "/api/metrics/history?kind=node&name=node01.example.org"
	get(history, false, 401, "unauthorized")
	get(history, true, 503, "metrics_disabled")
	app.metricsEnabled = true
	get(history+"&from=10&to=10", true, 400, "invalid_metrics_query")
	get(history+"&from=10&to=5000000", true, 400, "invalid_metrics_query")
	get(history, true, 503, "metrics_unavailable")
}
