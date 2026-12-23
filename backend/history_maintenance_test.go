package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryMaintenance(t *testing.T) {
	ctx := t.Context()
	db := partitionTestDB(t)
	a := &historyArchive{db: db, cluster: "test", postgres: true}
	if err := a.init(ctx); err != nil {
		t.Fatal(err)
	}
	// Upgrade an installation with the previous pending-hour layout.
	if _, err := db.Exec("ALTER TABLE ageui_history_pending DROP COLUMN queued_at"); err != nil {
		t.Fatal(err)
	}
	if err := a.init(ctx); err != nil {
		t.Fatal(err)
	}
	app := &application{historyArchive: a, jobs: &jobCache{}}
	m := app.initMonitoring(backendConfig{metrics: metricsConfig{driver: "postgres", clusterID: "test"}})
	// January locally, December in UTC.
	now := time.Date(2024, 1, 1, 1, 0, 0, 0, time.FixedZone("MSK", 10800))
	for range 2 {
		if err := a.prepareMonths(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.months) != 0 {
		t.Fatal("preparation modified importer cache")
	}
	for _, parent := range []string{"ageui_history_job", "ageui_history_execution"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM pg_inherits WHERE inhparent=to_regclass($1)
   AND inhrelid IN (to_regclass($1||'_2023_12'),to_regclass($1||'_2024_01'),to_regclass($1||'_2024_02'))`, parent).Scan(&count); err != nil || count != 3 {
			t.Fatalf("prepared %s: %d %v", parent, count, err)
		}
	}
	if err := a.analyzeHistory(ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "accounting")
	if err := os.WriteFile(path, []byte("q:n:g:alice:one:1:a:0:1704067100:1704067190:1704067200:0:0:10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE ageui_history_pending SET queued_at=now()-interval '2 minutes'"); err != nil {
		t.Fatal(err)
	}
	if err := a.analyzeHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.samplePostgres(ctx); err != nil {
		t.Fatal(err)
	}
	requireMetrics(t, m, `ageui_history_partitions{cluster="test",table="ageui_history_job"} 3`,
		`ageui_history_rollup_pending_hours{cluster="test"} 1`, `ageui_history_rollup_ready{cluster="test"} 0`,
		`ageui_history_last_analyze_timestamp_seconds{cluster="test",kind="rollup"} 0`)
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, family := range families {
		for _, metric := range family.Metric {
			value := metric.GetGauge().GetValue()
			switch family.GetName() {
			case "ageui_history_rollup_lag_seconds":
				if value >= 120 && value < 300 {
					found["lag"] = true
				}
			case "ageui_history_table_bytes", "ageui_history_index_bytes":
				if value > 0 {
					found[family.GetName()] = true
				}
			}
		}
	}
	if len(found) != 3 {
		t.Fatalf("missing size or queue age readings: %v", found)
	}
	read := func() time.Time {
		t.Helper()
		var at time.Time
		if err := db.QueryRow("SELECT analyzed_at FROM ageui_history_maintenance WHERE kind='history'").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	first := read()
	if more, err := a.refreshRollups(ctx); err != nil || !more {
		t.Fatalf("refresh %t %v", more, err)
	}
	if err := a.analyzeHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if !read().Equal(first) {
		t.Fatal("unchanged history was analyzed twice")
	}
	if err := a.samplePostgres(ctx); err != nil {
		t.Fatal(err)
	}
	requireMetrics(t, m, `ageui_history_postgres_sample_success{cluster="test"} 1`,
		`ageui_history_rollup_pending_hours{cluster="test"} 0`, `ageui_history_rollup_ready{cluster="test"} 1`,
		`ageui_history_rollup_lag_seconds{cluster="test"} 0`)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM ageui_history_maintenance WHERE committed>0").Scan(&count); err != nil || count != 2 {
		t.Fatalf("maintenance checkpoints: %d %v", count, err)
	}
	if _, err := db.Exec("UPDATE ageui_history_maintenance SET analyzed_at=now()-interval '8 days',committed=0"); err != nil {
		t.Fatal(err)
	}
	if err := a.analyzeHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if !read().After(first) {
		t.Fatal("stale statistics were not refreshed")
	}
	if _, err := db.Exec("CREATE TABLE ageui_ha_cluster(cluster text,epoch bigint); INSERT INTO ageui_ha_cluster VALUES('test',2)"); err != nil {
		t.Fatal(err)
	}
	stale := context.WithValue(ctx, termKey{}, term{cluster: "test", epoch: 1})
	if err := a.prepareMonths(stale, now.AddDate(1, 0, 0)); err == nil {
		t.Fatal("stale leader prepared partitions")
	}
	if err := a.analyzeHistory(stale); err == nil {
		t.Fatal("stale leader ran maintenance")
	}
}
