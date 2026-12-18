package main

import (
	"context"
	"encoding/json"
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
			_, err = writer.db.ExecContext(ctx, "DELETE FROM ageui_metric_rollups WHERE cluster_id IN ($1, $2)", cfg.clusterID, cfg.clusterID+"-other")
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

	add(writer, now.Add(2*time.Minute), 18)
	minuteHistory, err := reader.queueSlotsHistory(ctx, []string{"compute.q"}, now.Unix(), now.Add(3*time.Minute).Unix())
	if err != nil || minuteHistory.StepSeconds != 60 || len(minuteHistory.Points) != 2 ||
		minuteHistory.Points[0] != (queueSlotPoint{At: now.Unix(), UsedSlots: 12, TotalSlots: 24, Samples: 1}) ||
		minuteHistory.Points[1].At-minuteHistory.Points[0].At != 120 {
		t.Fatalf("unexpected minute slot history %+v: %v", minuteHistory, err)
	}
	longHistory, err := reader.queueSlotsHistory(ctx, []string{"compute.q"}, now.Unix(), now.Add(maxUtilizationRange).Unix())
	if err != nil || longHistory.StepSeconds != 6*60*60 || len(longHistory.Points) != 1 {
		t.Fatalf("unexpected aggregated slot history %+v: %v", longHistory, err)
	}
	longPoint := longHistory.Points[0]
	if longPoint.UsedSlots != 15 || longPoint.TotalSlots != 24 || longPoint.Samples != 2 || longPoint.Peak == nil || *longPoint.Peak != 75 {
		t.Fatalf("unexpected aggregated slot point %+v", longPoint)
	}
	for _, row := range []metricRow[queueMetric]{
		{name: "gpu.q", data: queueMetric{queueSlots: queueSlots{Used: 2, Total: 8}}},
		{name: "excluded.q", data: queueMetric{queueSlots: queueSlots{Used: 100, Total: 100}}},
	} {
		if err := writeMetrics(ctx, writer, queueMetricKind, now, []metricRow[queueMetric]{row}); err != nil {
			t.Fatal(err)
		}
	}
	selection := []string{"compute.q", "gpu.q", "gpu.q", "unreported.q"}
	combined, err := reader.queueSlotsHistory(ctx, selection, now.Unix(), now.Add(maxUtilizationRange).Unix())
	if err != nil || len(combined.Points) != 1 ||
		combined.Points[0] != (queueSlotPoint{At: now.Unix(), UsedSlots: 16, TotalSlots: 28, Samples: 2}) {
		t.Fatalf("unexpected history of selected queues %+v: %v", combined, err)
	}
	split, err := reader.queryUtilization(ctx, queueSlotsView, queueMetricKind, selection, now.Unix(), now.Add(maxUtilizationRange).Unix(), true)
	if err != nil || len(split.Series) != 2 || split.Series[0].Name != "compute.q" || split.Series[1].Name != "gpu.q" ||
		len(split.Series[0].Points) != 1 || len(split.Series[1].Points) != 1 ||
		split.Series[0].Points[0].Used != 15 || split.Series[0].Points[0].Samples != 2 ||
		split.Series[1].Points[0].Used != 2 || split.Series[1].Points[0].Samples != 1 {
		t.Fatalf("unexpected separate queue history %+v: %v", split, err)
	}
	processorsA, processorsB := 8, 32
	cpuA, cpuB := 50.0, 25.0
	ramUsedA, ramTotalA, ramUsedB, ramTotalB := float64(8<<30), float64(16<<30), float64(16<<30), float64(64<<30)
	nodes := []metricRow[nodeMetric]{
		{name: "a.example", data: nodeMetric{Processors: &processorsA, CPUPercent: &cpuA, MemoryUsedBytes: &ramUsedA, MemoryTotalBytes: &ramTotalA}},
		{name: "b.example", data: nodeMetric{Processors: &processorsB, CPUPercent: &cpuB, MemoryUsedBytes: &ramUsedB, MemoryTotalBytes: &ramTotalB}},
		{name: "unreported.example", data: nodeMetric{Processors: &processorsB, MemoryTotalBytes: &ramTotalB}},
	}
	if err := writeMetrics(ctx, writer, nodeMetricKind, now, nodes); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		view             string
		used, total      float64
		usedA, capacityA float64
	}{
		{nodeCPUView, 12, 40, 4, 8},
		{nodeRAMView, 24 << 30, 80 << 30, 8 << 30, 16 << 30},
	} {
		series, err := reader.utilizationHistory(ctx, tc.view, nodeMetricKind,
			[]string{"a.example", "b.example", "unreported.example"}, now.Unix(), now.Add(time.Minute).Unix())
		if err != nil || len(series.Points) != 1 ||
			series.Points[0] != (utilizationPoint{At: now.Unix(), Used: tc.used, Total: tc.total, Samples: 1}) {
			t.Fatalf("unexpected %s utilization %+v: %v", tc.view, series, err)
		}
		split, err := reader.queryUtilization(ctx, tc.view, nodeMetricKind, []string{"a.example", "b.example", "unreported.example"},
			now.Unix(), now.Add(time.Minute).Unix(), true)
		if err != nil || len(split.Series) != 2 || split.Series[0].Name != "a.example" || len(split.Series[0].Points) != 1 ||
			split.Series[0].Points[0] != (utilizationPoint{At: now.Unix(), Used: tc.usedA, Total: tc.capacityA, Samples: 1}) {
			t.Fatalf("unexpected separate %s utilization %+v: %v", tc.view, split, err)
		}
	}
	testMetricsCompaction(t, ctx, writer, reader)
	testQueueJobs(t, ctx, writer, reader)
}

func testMetricsCompaction(t *testing.T, ctx context.Context, writer, reader *metricsStore) {
	t.Helper()
	now := time.Now().UTC()
	boundary := now.Add(-metricsRawWindow).Truncate(metricsRollupInterval)
	archive := boundary.Add(-10 * time.Minute)
	writer.cfg.retention = 90 * 24 * time.Hour
	write := func(name string, at time.Time, used, total int) {
		t.Helper()
		if err := writeMetrics(ctx, writer, queueMetricKind, at, []metricRow[queueMetric]{
			{name: name, data: queueMetric{queueSlots: queueSlots{Used: used, Total: total}}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	write("archived.q", archive, 8, 10)
	write("archived.q", archive.Add(2*time.Minute), 2, 10)
	write("other-archived.q", archive.Add(time.Minute), 4, 20)
	write("other-archived.q", archive.Add(2*time.Minute), 6, 20)
	write("archived.q", boundary, 3, 10)
	write("archived.q", boundary.Add(time.Minute), 4, 10)
	one, two := 8, 24
	cpu1, cpu2 := 50.0, 25.0
	ramUsed, ramTotal := float64(8<<30), float64(16<<30)
	disabled, enabled := "d", ""
	for _, sample := range []struct {
		at   time.Time
		data nodeMetric
	}{
		{archive, nodeMetric{Processors: &one, CPUPercent: &cpu1, MemoryUsedBytes: &ramUsed, MemoryTotalBytes: &ramTotal,
			Queues: []nodeQueue{{Name: "archived.q", State: &disabled}}}},
		{archive.Add(time.Minute), nodeMetric{Processors: &two, CPUPercent: &cpu2,
			Queues: []nodeQueue{{Name: "archived.q", State: &enabled}}}},
	} {
		if err := writeMetrics(ctx, writer, nodeMetricKind, sample.at, []metricRow[nodeMetric]{{name: "archived.node", data: sample.data}}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := writer.compactMetrics(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	history, err := reader.history(ctx, queueMetricKind, "archived.q", archive.Unix(), now.Unix())
	if err != nil || len(history) != 3 || history[0].ResolutionSeconds != 300 || history[0].Samples != 2 ||
		history[0].Peaks[queueSlotsView] != 80 || history[1].SampledAt != boundary.Unix() ||
		history[1].ResolutionSeconds != 0 || history[2].SampledAt != boundary.Add(time.Minute).Unix() {
		t.Fatalf("unexpected mixed-resolution history %+v: %v", history, err)
	}
	var data queueMetric
	if err := json.Unmarshal(history[0].Data, &data); err != nil || data.Used != 5 || data.Total != 10 {
		t.Fatalf("unexpected averaged slot data %+v: %v", data, err)
	}
	single, err := reader.queueSlotsHistory(ctx, []string{"archived.q"}, archive.Unix(), boundary.Add(3*time.Minute).Unix())
	if err != nil || single.StepSeconds != 300 || len(single.Points) != 2 || single.Points[0].Samples != 2 ||
		single.Points[0].Peak == nil || *single.Points[0].Peak != 80 || single.Points[1].At-single.Points[0].At != 600 {
		t.Fatalf("unexpected single queue chart %+v: %v", single, err)
	}
	combined, err := reader.queueSlotsHistory(ctx, []string{"archived.q", "other-archived.q"}, archive.Unix(), boundary.Unix())
	if err != nil || len(combined.Points) != 1 || combined.Points[0].Samples != 3 ||
		combined.Points[0].UsedSlots != 20.0/3 || combined.Points[0].TotalSlots != 20 || combined.Points[0].Peak != nil {
		t.Fatalf("unexpected combined archive %+v: %v", combined, err)
	}
	for _, tc := range []struct {
		view        string
		samples     int
		used, total float64
	}{
		{nodeCPUView, 2, 5, 16},
		{nodeRAMView, 1, 8 << 30, 16 << 30},
	} {
		series, err := reader.utilizationHistory(ctx, tc.view, nodeMetricKind, []string{"archived.node"}, archive.Unix(), boundary.Unix())
		if err != nil || len(series.Points) != 1 || series.Points[0].Used != tc.used || series.Points[0].Total != tc.total ||
			series.Points[0].Samples != tc.samples || series.Points[0].Peak == nil || *series.Points[0].Peak != 50 {
			t.Fatalf("unexpected archived %s %+v: %v", tc.view, series, err)
		}
	}
	nodeHistory, err := reader.history(ctx, nodeMetricKind, "archived.node", archive.Unix(), boundary.Unix())
	var node nodeMetric
	if err != nil || len(nodeHistory) != 1 || json.Unmarshal(nodeHistory[0].Data, &node) != nil ||
		len(node.Queues) != 1 || node.Queues[0].State == nil || *node.Queues[0].State != "" {
		t.Fatalf("archived node lost the last reported queue state: %+v (%v)", nodeHistory, err)
	}
	if err := writer.expire(ctx, now.Add(writer.cfg.retention)); err != nil {
		t.Fatal(err)
	}
	history, err = reader.history(ctx, queueMetricKind, "archived.q", archive.Unix(), now.Unix())
	if err != nil || len(history) != 0 {
		t.Fatalf("expired rollup or minute records remained: %+v (%v)", history, err)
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
	get(history+"&view=queue_slots", true, 400, "invalid_metrics_query")
	get(history+"&view=queue_jobs", true, 400, "invalid_metrics_query")
	get("/api/metrics/history?kind=queue&name=compute.q&view=queue_jobs", true, 503, "metrics_unavailable")
	get(history+"&view=node_cpu&name=node02.example.org", true, 503, "metrics_unavailable")
	get(history+"&view=node_cpu&mode=separate", true, 503, "metrics_unavailable")
	get(history+"&mode=separate", true, 400, "invalid_metrics_query")
	get(history+"&view=node_cpu&mode=separate"+strings.Repeat("&name=node02.example.org", maxUtilizationSeries), true, 400, "invalid_metrics_query")
	get("/api/metrics/history?kind=queue&name=compute.q&view=node_ram", true, 400, "invalid_metrics_query")
	get(history+"&name=second", true, 400, "invalid_metrics_query")
	get("/api/metrics/history?kind=queue&name=compute.q&name=&view=queue_slots", true, 400, "invalid_metrics_query")
	get("/api/metrics/history?kind=queue&name=compute.q&name=gpu.q&view=queue_slots", true, 503, "metrics_unavailable")
	get("/api/metrics/history?kind=queue&name=compute.q&view=queue_slots&from=0&to=7776001", true, 400, "invalid_metrics_query")
	get(history, true, 503, "metrics_unavailable")
}

func testQueueJobs(t *testing.T, ctx context.Context, writer, reader *metricsStore) {
	t.Helper()
	now := time.Now().UTC().Truncate(5 * time.Minute)
	names := []string{"a.q", "b.q", "a.q"}
	write := func(at time.Time, count int) {
		avg := 2.0
		q := queueMetric{queueSlots: queueSlots{Used: count * 2}, Jobs: &queueJobStats{Count: count, AverageSlots: &avg}}
		other := 4.0
		r := queueMetric{queueSlots: queueSlots{Used: 4}, Jobs: &queueJobStats{Count: 1, AverageSlots: &other}}
		if count == 0 {
			q.Jobs.AverageSlots = nil
		}
		if err := writeMetrics(ctx, writer, queueMetricKind, at, []metricRow[queueMetric]{{name: "a.q", data: q}, {name: "b.q", data: r}}); err != nil {
			t.Fatal(err)
		}
	}
	write(now, 3)
	write(now.Add(time.Minute), 0)
	if err := writeMetrics(ctx, writer, queueMetricKind, now.Add(2*time.Minute), []metricRow[queueMetric]{{name: "a.q", data: queueMetric{}}}); err != nil {
		t.Fatal(err)
	}
	got, err := reader.queueJobsHistory(ctx, names, now.Unix(), now.Add(24*time.Hour).Unix(), false)
	if err != nil || len(got.Series) != 1 || len(got.Series[0].Points) != 1 {
		t.Fatalf("queue jobs %+v: %v", got, err)
	}
	p := got.Series[0].Points[0]
	if p.Jobs != 2.5 || p.Peak != 4 || p.Samples != 2 || p.UsedSlots != 7 || p.AverageSlots == nil || *p.AverageSlots != 2.8 {
		t.Fatalf("wrong combined jobs %+v", p)
	}
	split, err := reader.queueJobsHistory(ctx, names, now.Unix(), now.Add(3*time.Minute).Unix(), true)
	if err != nil || len(split.Series) != 2 || len(split.Series[0].Points) != 2 || split.Series[0].Points[1].Jobs != 0 || split.Series[0].Points[1].AverageSlots != nil {
		t.Fatalf("separate queue jobs %+v: %v", split, err)
	}
	old := now.Add(-26 * time.Hour)
	write(old, 3)
	write(old.Add(time.Minute), 1)
	if err := writer.compactMetrics(ctx, now); err != nil {
		t.Fatal(err)
	}
	archived, err := reader.queueJobsHistory(ctx, names, old.Unix(), old.Add(time.Hour).Unix(), false)
	if err != nil || !archived.Compacted || len(archived.Series) != 1 || archived.Series[0].Points[0].Jobs != 3 || archived.Series[0].Points[0].Samples != 2 {
		t.Fatalf("archived jobs %+v: %v", archived, err)
	}
}
