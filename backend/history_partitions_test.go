package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Isolate the pre-partition layout and DDL from the other history tests.
func partitionTestDB(t testing.TB) *sql.DB {
	t.Helper()
	dsn := os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := fmt.Sprintf("ageui_partition_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestHistoryPostgresPartitions(t *testing.T) {
	ctx := context.Background()
	db := partitionTestDB(t)
	// The original PostgreSQL layout shares its base schema with SQLite.
	a := &historyArchive{db: db, cluster: "test", needsClusterIndex: true}
	if err := a.init(ctx); err != nil {
		t.Fatal(err)
	}
	a.postgres = true
	if err := a.init(ctx); err != nil || a.months != nil {
		t.Fatalf("startup converted an existing database: %v", err)
	}
	path := filepath.Join(t.TempDir(), "accounting")
	var contents string
	add := func(name string, ended int64) {
		t.Helper()
		contents += fmt.Sprintf("queue:node:g:alice:%s:42:acct:0:100:110:%d:0:0:10\n", name, ended)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	feb := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC).Unix()
	add("jan", feb-1)
	old, err := a.page(ctx, "alice", "", 10, historyFilters{}, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	add("feb", feb)
	// A mismatched current version must abort the complete conversion.
	if _, err := db.Exec("UPDATE ageui_history_job SET ended=ended+1 WHERE valid_until IS NULL"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(historyPartitionsSQL); err == nil || !strings.Contains(err.Error(), "indexes disagree") {
		t.Fatalf("expected migration rollback, got %v", err)
	}
	if _, err := db.Exec("UPDATE ageui_history_job SET ended=ended-1 WHERE valid_until IS NULL"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := db.Exec("SET TIME ZONE 'America/New_York'; " + historyPartitionsSQL); err != nil {
			t.Fatal(err)
		}
	}
	a = &historyArchive{db: db, cluster: "test", postgres: true, needsClusterIndex: true}
	if err := a.init(ctx); err != nil || a.months == nil {
		t.Fatalf("missing partition schema: %v", err)
	}
	check := func(cursor, want string) {
		t.Helper()
		page, err := a.page(ctx, "alice", cursor, 10, historyFilters{}, 0, false)
		if err != nil || len(page.Jobs) != 1 || page.Jobs[0].Name != want {
			t.Fatalf("want %s, got %+v: %v", want, page, err)
		}
	}
	check(old.SnapshotCursor, "jan")
	check("", "feb")
	add("late", feb-32*86400)
	check("", "feb")
	add("retry", feb)
	check("", "retry")
	add("march", feb+29*86400)
	check("", "march")
	check(old.SnapshotCursor, "jan")
	// Check both the migration and automatic index creation on future months.
	var indexed, months int
	if err := db.QueryRow(`SELECT
 (SELECT count(*) FROM pg_inherits WHERE inhparent='ageui_history_cluster_failed_id'::regclass),
 (SELECT count(*) FROM pg_inherits WHERE inhparent='ageui_history_job'::regclass)`).Scan(&indexed, &months); err != nil || indexed != months || months == 0 {
		t.Fatalf("failure index covers %d/%d partitions: %v", indexed, months, err)
	}
	records, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{42, 100}, "", true)
	if err != nil || len(records) != 5 {
		t.Fatalf("records after migration: %d %v", len(records), err)
	}
	for _, table := range []string{"ageui_history_job", "ageui_history_execution"} {
		var plan string
		err := db.QueryRow("EXPLAIN (FORMAT JSON) SELECT count(*) FROM "+table+" WHERE ended >= $1 AND ended < $2", feb, feb+29*86400).Scan(&plan)
		if err != nil || !strings.Contains(plan, table+"_2024_02") || strings.Contains(plan, table+"_2024_01") || strings.Contains(plan, table+"_2024_03") {
			t.Fatalf("partition pruning failed: %v %s", err, plan)
		}
	}
}

func historyBenchmarkSource(b *testing.B, count int) (string, int64) {
	b.Helper()
	var data strings.Builder
	padding := strings.Repeat("x", 380)
	for i := 0; i < count; i++ {
		end := int64(1704067200 + i*300)
		fmt.Fprintf(&data, "batch.q:node%d:group:user%d:job%d:%d:acct:0:%d:%d:%d:0:%d:10%s:1:3.5:%s\n", i%50, i%20, i, i+1, end-60, end-10, end, i%9, strings.Repeat(":", 21)+"4", padding)
	}
	path := filepath.Join(b.TempDir(), "accounting")
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		b.Fatal(err)
	}
	return path, int64(data.Len())
}

func BenchmarkHistoryPostgresSummary(b *testing.B) {
	ctx := context.Background()
	const count = 20000
	path, _ := historyBenchmarkSource(b, count)
	db := partitionTestDB(b)
	defer db.Close()
	a := &historyArchive{db: db, cluster: "bench", postgres: true, needsClusterIndex: true}
	if err := a.init(ctx); err != nil {
		b.Fatal(err)
	}
	if err := a.importAccounting(ctx, path); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"totals_with_rows", "summary", "cached_summary"} {
		b.Run(mode, func(b *testing.B) {
			f := historyFilters{cluster: true, sortBy: "id", summaryOnly: mode != "totals_with_rows"}
			for b.Loop() {
				if mode != "cached_summary" {
					a.cache.clearForBenchmark()
				}
				page, err := a.page(ctx, "", "", 20, f, 0, false)
				if err != nil || page.TotalPages != count/20 || (f.summaryOnly && len(page.Jobs) != 0) {
					b.Fatalf("invalid summary: %v pages=%d", err, page.TotalPages)
				}
			}
		})
	}
}

// Use -benchtime=1x -count=3 to compare complete imports in fresh schemas.
func BenchmarkHistoryPostgresImport(b *testing.B) {
	b.StopTimer()
	const count = 20000
	ctx := context.Background()
	path, size := historyBenchmarkSource(b, count)
	b.SetBytes(size)
	for i := 0; i < b.N; i++ {
		db := partitionTestDB(b)
		a := &historyArchive{db: db, cluster: "bench", postgres: true, needsClusterIndex: true}
		if err := a.init(ctx); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		err := a.importAccounting(ctx, path)
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
		var jobs, execs int
		if err = db.QueryRow("SELECT (SELECT count(*) FROM ageui_history_job), (SELECT sum(executions) FROM ageui_history_daily)").Scan(&jobs, &execs); err != nil || jobs != count || execs != count {
			b.Fatalf("jobs=%d executions=%d err=%v", jobs, execs, err)
		}
		db.Close()
	}
	b.ReportMetric(float64(count*b.N)/b.Elapsed().Seconds(), "records/s")
}

func TestHistoryPostgresBatchRollback(t *testing.T) {
	ctx := context.Background()
	db := partitionTestDB(t)
	a := &historyArchive{db: db, cluster: "test", postgres: true}
	if err := a.init(ctx); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "accounting")
	input := "one.q:node:g:alice:old:7:acct:0:100:110:120:0:0:10\n"
	write := func() {
		t.Helper()
		if err := os.WriteFile(source, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if err := a.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	cp, err := a.loadCheckpoint(ctx, source, postgresArchiveID)
	if err != nil {
		t.Fatal(err)
	}
	input += "one.q:node:g:alice:retry:7:acct:0:100:110:130:0:1:20\n" +
		"one.q:node:g:alice:late:7:acct:0:100:110:115:0:0:5\n" +
		"two.q:node:g:bob:job,\\\"引号:7:acct:0:100:0:140:0:0:unknown\n"
	write()
	// Force the last statement of the batch to fail, after COPY and job updates.
	if _, err := db.Exec("ALTER TABLE ageui_history_daily ADD CONSTRAINT test_failure CHECK (owner_name <> 'bob')"); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(ctx, source); err == nil {
		t.Fatal("expected daily insert to fail")
	}
	if current, err := a.loadCheckpoint(ctx, source, postgresArchiveID); err != nil || current != cp {
		t.Fatalf("checkpoint advanced: %+v %v", current, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM ageui_history_execution").Scan(&count); err != nil || count != 1 {
		t.Fatalf("partial COPY: %d %v", count, err)
	}
	if _, err := db.Exec("ALTER TABLE ageui_history_daily DROP CONSTRAINT test_failure"); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	for owner, want := range map[string]string{"alice": "retry", "bob": "job,\\\"引号"} {
		page, err := a.page(ctx, owner, "", 10, historyFilters{}, 0, false)
		if err != nil || len(page.Jobs) != 1 || page.Jobs[0].Name != want {
			t.Fatalf("wrong job for %s: %+v %v", owner, page, err)
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM ageui_history_daily WHERE cpu_seconds IS NULL AND
 ((owner_name='alice' AND executions=3 AND runtime_seconds=35) OR
 (owner_name='bob' AND executions=1 AND runtime_seconds IS NULL))`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("incorrect daily totals after retry: %d %v", count, err)
	}
}
