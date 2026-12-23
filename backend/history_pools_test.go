package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryPoolConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(path, []byte("host=standby\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGEUI_DB_REPORT_DSN_FILE", path)
	t.Setenv("AGEUI_DB_REPORT_DSN", "")
	t.Setenv("AGEUI_HISTORY_STATS_MAX_CONCURRENT", "5")
	t.Setenv("AGEUI_REPORT_MAX_CONCURRENT", "3")
	t.Setenv("AGEUI_HISTORY_STATS_TIMEOUT", "8s")
	parse := func(extra ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), append([]string{"-db-driver=postgres", "-db-postgres-dsn=host=primary"}, extra...))
	}
	cfg, err := parse()
	if err != nil || cfg.metrics.reportDSN != "host=standby" || cfg.api.reportMax != 3 || cfg.api.statsMax != 5 || cfg.api.statsTimeout != 8*time.Second {
		t.Fatalf("bad standby config %v", err)
	}
	cfg, err = parse("-db-report-dsn=host=other", "-report-max-concurrent=1")
	if err != nil || cfg.metrics.reportDSN != "host=other" || cfg.api.reportMax != 1 {
		t.Fatalf("flag override: %v", err)
	}
	for _, args := range [][]string{{"-db-driver=none"}, {"-db-report-dsn=x", "-db-report-dsn-file=" + path}, {"-report-max-concurrent=0"}, {"-history-stats-max-concurrent=0"}, {"-history-stats-timeout=0s"}} {
		if _, err := parse(args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestHistoryPoolAdmission(t *testing.T) {
	cfg := defaultAPIConfig()
	cfg.statsMax, cfg.historyMax, cfg.reportMax = 1, 1, 1
	limits := newAPILimits(cfg, nil)
	acquire := func(path string, report, postgres, allowed bool) func() {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/jobs/history"+path, nil)
		_, release := limits.historyRequest(w, r, "alice", report, postgres)
		if (release != nil) != allowed || !allowed && w.Code != 429 {
			t.Fatalf("path %s got %d", path, w.Code)
		}
		return release
	}
	defer acquire("/report", true, true, true)()
	acquire("/report", true, true, false)
	defer acquire("?pagination=timeline", false, true, true)()
	acquire("?options=1", false, true, false)
	acquire("?pagination=summary", false, true, false)
	defer acquire("?pagination=cursor", false, true, true)()
	acquire("/report", true, false, false)
}

func TestHistoryPoolIsolation(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cfg := metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: fmt.Sprintf("pool-%d", time.Now().UnixNano())}
	a, err := openHistoryArchive(ctx, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	limits := defaultAPIConfig()
	limits.historyMax, limits.statsMax, limits.reportMax = 1, 1, 1
	cfg.reportDSN = os.Getenv("AGEUI_TEST_REPORT_STANDBY_DSN")
	if err = a.openPools(cfg, limits); err != nil {
		t.Fatal(err)
	}
	defer a.closePools()
	path := filepath.Join(t.TempDir(), "accounting")
	if err = os.WriteFile(path, []byte("q:n:g:alice:one:1:a:0:100:110:120:0:0:10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	hold := func(db *sql.DB) *sql.Conn {
		t.Helper()
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	report := hold(a.pools.reports)
	defer report.Close()
	stats := hold(a.pools.stats)
	defer stats.Close()
	interactive := hold(a.db)
	defer interactive.Close()
	if err = a.importAccounting(ctx, path); err != nil {
		t.Fatal(err)
	}
	interactive.Close()
	w1, w2 := hold(a.pools.workers), hold(a.pools.workers)
	defer w1.Close()
	defer w2.Close()
	page, err := a.page(ctx, "alice", "", 20, historyFilters{}, 0, true)
	if err != nil || len(page.Jobs) != 1 {
		t.Fatalf("page %v %v", page, err)
	}
	if _, err = a.cachedDetails(ctx, "alice", historyJobKey{1, 100}, "", true); err != nil {
		t.Fatal(err)
	}
	busy, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	_, err = a.cachedReport(busy, "alice", "month", historyFilters{until: 86400}, false, time.UTC)
	stop()
	if err == nil {
		t.Fatal("busy report pool did not block report")
	}
	report.Close()
	other := hold(a.db)
	defer other.Close()
	stats.Close()
	if _, err = a.page(ctx, "alice", "", 20, historyFilters{summaryOnly: true}, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err = a.cachedReport(ctx, "alice", "month", historyFilters{until: 86400}, false, time.UTC); err != nil {
		t.Fatal(err)
	}
	if cfg.reportDSN != "" {
		for {
			standby, err := runHistoryReport(ctx, a, func(tx *sql.Tx) (bool, error) {
				var onStandby bool
				err := tx.QueryRowContext(ctx, "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'").Scan(&onStandby)
				return onStandby, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if standby {
				break
			}
			if ctx.Err() != nil {
				t.Fatal("standby never caught up")
			}
			time.Sleep(50 * time.Millisecond)
		}
		a.pools.replica.Close()
		rows, err := a.report(ctx, "alice", 0, 86400)
		if err != nil || len(rows) != 1 || rows[0].Executions != 1 {
			t.Fatalf("primary fallback: %v %v", rows, err)
		}
	}
}

// Requires a disposable physical replica with administrative access. Never
// change WAL playback when running the regular PostgreSQL test suite.
func TestHistoryPoolReplicaLag(t *testing.T) {
	if os.Getenv("AGEUI_TEST_PAUSE_REPORT_REPLICA") != "1" {
		t.Skip("requires disposable standby")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cfg := metricsConfig{driver: "postgres", clusterID: fmt.Sprintf("lag-%d", time.Now().UnixNano()), postgresDSN: os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN"), reportDSN: os.Getenv("AGEUI_TEST_REPORT_STANDBY_DSN")}
	if cfg.postgresDSN == "" || cfg.reportDSN == "" {
		t.Fatal("missing test DSNs")
	}
	a, err := openHistoryArchive(ctx, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	if err = a.openPools(cfg, defaultAPIConfig()); err != nil {
		t.Fatal(err)
	}
	defer a.closePools()
	source := filepath.Join(t.TempDir(), "accounting")
	input := ""
	add := func(id int) {
		t.Helper()
		input += fmt.Sprintf("q:n:g:alice:job:%d:a:0:100:110:120:0:0:10\n", id)
		if err := os.WriteFile(source, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, source); err != nil {
			t.Fatal(err)
		}
	}
	add(1)
	for {
		c, e := a.standbyConn(ctx)
		if e == nil {
			c.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal(e)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err = a.pools.replica.ExecContext(ctx, "SELECT pg_wal_replay_pause()"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		resume, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := a.pools.replica.ExecContext(resume, "SELECT pg_wal_replay_resume()"); err != nil {
			t.Error(err)
		}
	}()
	add(2)
	if conn, err := a.standbyConn(ctx); err == nil {
		conn.Close()
		t.Fatal("stale standby accepted")
	}
	rows, err := a.periodReport(ctx, "alice", historyFilters{until: 86400}, "month", nil, time.UTC)
	if err != nil || len(rows) != 1 || rows[0].Executions != 2 || rows[0].Jobs != 2 {
		t.Fatalf("outdated results: %+v %v", rows, err)
	}
}
