package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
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
	t.Setenv("AGEUI_HISTORY_READ_MODE", "")
	t.Setenv("AGEUI_DB_HISTORY_READ_DSN", "")
	t.Setenv("AGEUI_DB_HISTORY_READ_DSN_FILE", "")
	t.Setenv("AGEUI_DB_REPORT_DSN_FILE", path)
	t.Setenv("AGEUI_DB_REPORT_DSN", "")
	t.Setenv("AGEUI_HISTORY_STATS_MAX_CONCURRENT", "5")
	t.Setenv("AGEUI_REPORT_MAX_CONCURRENT", "3")
	t.Setenv("AGEUI_HISTORY_STATS_TIMEOUT", "8s")
	t.Setenv("AGEUI_HISTORY_REPLICA_RETRY_INTERVAL", "12s")
	parse := func(extra ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), append([]string{"-db-driver=postgres", "-db-postgres-dsn=host=primary"}, extra...))
	}
	cfg, err := parse()
	if err != nil || cfg.metrics.reportDSN != "host=standby" || cfg.metrics.historyReadDSN != "" || cfg.api.reportMax != 3 || cfg.api.statsMax != 5 || cfg.api.statsTimeout != 8*time.Second || cfg.api.replicaRetry != 12*time.Second {
		t.Fatalf("bad standby config %v", err)
	}
	cfg, err = parse("-db-report-dsn=host=other", "-report-max-concurrent=1")
	if err != nil || cfg.metrics.reportDSN != "host=other" || cfg.api.reportMax != 1 {
		t.Fatalf("flag override: %v", err)
	}
	cfg, err = parse("-history-read-mode=prefer-replica")
	if err != nil || cfg.metrics.historyReadDSN != "host=standby" {
		t.Fatalf("shared standby: %v", err)
	}
	t.Setenv("AGEUI_DB_HISTORY_READ_DSN_FILE", path)
	cfg, err = parse("-db-report-dsn=host=report")
	if err != nil || cfg.metrics.historyReadDSN != "host=standby" || cfg.metrics.reportDSN != "host=report" {
		t.Fatalf("independent DSNs: %v", err)
	}
	cfg, err = parse("-db-history-read-dsn=host=stats")
	if err != nil || cfg.metrics.historyReadDSN != "host=stats" {
		t.Fatalf("override: %v", err)
	}
	cfg, err = parse("-history-read-mode=primary", "-history-replica-retry-interval=2s")
	if err != nil || cfg.metrics.historyReadDSN != "" || cfg.api.replicaRetry != 2*time.Second {
		t.Fatalf("primary mode: %v", err)
	}
	t.Setenv("AGEUI_DB_HISTORY_READ_DSN_FILE", "")
	for _, args := range [][]string{{"-history-replica-retry-interval=0s"}, {"-history-read-mode=invalid"}, {"-db-report-dsn=", "-history-read-mode=prefer-replica"}, {"-db-history-read-dsn=x", "-db-history-read-dsn-file=" + path}, {"-db-driver=none"}, {"-db-report-dsn=x", "-db-report-dsn-file=" + path}, {"-report-max-concurrent=0"}, {"-history-stats-max-concurrent=0"}, {"-history-stats-timeout=0s"}} {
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
	cfg.historyReadDSN = cfg.reportDSN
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
		if a.pools.statsReplica.db == a.pools.reportReplica.db || a.pools.statsReplica.db.Stats().MaxOpenConnections != limits.statsMax {
			t.Fatal("missing dedicated statistics pool")
		}
		if a.pools.pageReplica.db == a.pools.statsReplica.db || a.pools.pageReplica.db == a.pools.reportReplica.db || a.pools.pageReplica.db.Stats().MaxOpenConnections != limits.historyMax {
			t.Fatal("missing dedicated page pool")
		}
		// Reports must not be a dependency of the statistics pool.
		waitForStatsReplica(t, ctx, a)
		app := &application{historyArchive: a, jobs: &jobCache{}}
		m := app.initMonitoring(backendConfig{metrics: cfg})
		held := hold(a.pools.reportReplica.db)
		defer held.Close()
		app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
		for _, query := range []string{
			"options=years", "options=1", "pagination=timeline",
			"pagination=summary&q=one&cursor=" + page.SnapshotCursor,
			"options=years", // served from cache
		} {
			req := httptest.NewRequest("GET", "/api/jobs/history?"+query, nil)
			req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
			w := httptest.NewRecorder()
			app.ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
			}
		}
		requireMetrics(t, m, fmt.Sprintf("ageui_history_stats_replica_reads_total{cluster=%q} 4", cfg.clusterID))
		// Simulate cancellation of a standby query after it produced partial data.
		attempts := 0
		result, err := runHistoryStats(ctx, a, func(work context.Context, db historyReader) (int, error) {
			attempts++
			if db != a.statsDB() {
				return -1, errors.New("standby query cancelled")
			}
			return 42, nil
		})
		if err != nil || attempts != 2 || result != 42 {
			t.Fatalf("standby retry: %d %d %v", result, attempts, err)
		}
		held.Close()

		for {
			standby, err := runHistoryReport(ctx, a, func(ctx context.Context, tx *sql.Tx) (bool, error) {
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
		checkStandbyRecovery(t, ctx, a, m)
		a.pools.statsReplica.db.Close()
		count, err := a.page(ctx, "alice", "", 20, historyFilters{countOnly: true}, 0, false)
		if err != nil || count.TotalJobs == nil || *count.TotalJobs != 1 {
			t.Fatalf("unavailable statistics standby: %+v %v", count, err)
		}
		requireMetrics(t, m, fmt.Sprintf("ageui_history_stats_fallbacks_total{cluster=%q} 5", cfg.clusterID))
		a.pools.reportReplica.db.Close()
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
	cfg.historyReadDSN = cfg.reportDSN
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
	add(2)
	app := &application{historyArchive: a, jobs: &jobCache{}}
	metrics := app.initMonitoring(backendConfig{metrics: cfg})
	checkPage := func(cursor string, number int, want int64) historyPage {
		t.Helper()
		page, err := a.page(ctx, "alice", cursor, 1, historyFilters{sortBy: "name"}, number, true)
		if err != nil || len(page.Jobs) != 1 || page.Jobs[0].ID != want || page.Jobs[0].Owner != "" {
			t.Fatalf("cursor=%s page=%d want=%d got=%+v err=%v", cursor, number, want, page, err)
		}
		return page
	}
	for {
		c, e := a.checkedStandby(ctx, a.reportDB(), a.pools.reportReplica.db)
		if e == nil {
			c.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatal(e)
		}
		time.Sleep(50 * time.Millisecond)
	}
	first := checkPage("", 0, 2)
	if first.NextCursor == "" || first.PreviousCursor != "" {
		t.Fatalf("first: %+v", first)
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_pages_replica_reads_total{cluster=%q} 1", cfg.clusterID))
	if _, err = a.pools.reportReplica.db.ExecContext(ctx, "SELECT pg_wal_replay_pause()"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		resume, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := a.pools.reportReplica.db.ExecContext(resume, "SELECT pg_wal_replay_resume()"); err != nil {
			t.Error(err)
		}
	}()
	add(3)
	for metrics.diagnosticSample(ctx)["replay_lag_bytes"]["history_replica"] <= 0 {
		if ctx.Err() != nil {
			t.Fatal("system status did not detect pending WAL on paused standby")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if conn, err := a.checkedStandby(ctx, a.reportDB(), a.pools.reportReplica.db); err == nil {
		conn.Close()
		t.Fatal("stale standby accepted")
	}
	found, err := a.page(ctx, "alice", "", 1, historyFilters{global: true, exactID: 3}, 0, true)
	if err != nil || len(found.Jobs) != 1 || found.Jobs[0].ID != 3 {
		t.Fatalf("stale search: %+v %v", found, err)
	}
	details, err := a.details(ctx, "alice", historyJobKey{3, 100}, "", true)
	if err != nil || len(details.Records) != 1 {
		t.Fatalf("stale card: %+v %v", details, err)
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_search_fallbacks_total{cluster=%q} 1", cfg.clusterID),
		fmt.Sprintf("ageui_history_details_fallbacks_total{cluster=%q} 1", cfg.clusterID))
	second := checkPage(first.NextCursor, 0, 1)
	if second.SnapshotCursor != first.SnapshotCursor || second.PreviousCursor == "" || second.NextCursor != "" {
		t.Fatalf("fallback: %+v", second)
	}
	latest := checkPage("", 0, 3)
	if latest.SnapshotCursor == first.SnapshotCursor {
		t.Fatal("new snapshot missed")
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_pages_fallbacks_total{cluster=%q} 2", cfg.clusterID))
	page, err := a.page(ctx, "alice", "", 20, historyFilters{summaryOnly: true}, 0, false)
	if err != nil || page.TotalJobs == nil || *page.TotalJobs != 3 {
		t.Fatalf("stale summary: %+v %v", page, err)
	}
	rows, err := a.periodReport(ctx, "alice", historyFilters{until: 86400}, "month", nil, time.UTC)
	if err != nil || len(rows) != 1 || rows[0].Executions != 3 || rows[0].Jobs != 3 {
		t.Fatalf("outdated results: %+v %v", rows, err)
	}

	if a.pools.reportReplica.recovery.paused() || a.pools.pageReplica.recovery.paused() || a.pools.statsReplica.recovery.paused() {
		t.Fatal("lag should bypass the standby only for the current request")
	}
	if _, err = a.pools.reportReplica.db.ExecContext(ctx, "SELECT pg_wal_replay_resume()"); err != nil {
		t.Fatal(err)
	}
	waitForStatsReplica(t, ctx, a)
	previous := checkPage(second.PreviousCursor, 0, 2)
	if previous.SnapshotCursor != first.SnapshotCursor || previous.NextCursor != first.NextCursor {
		t.Fatalf("previous: %+v", previous)
	}
	checkPage(first.SnapshotCursor, 2, 1)
	summary, err := a.page(ctx, "alice", first.SnapshotCursor, 1, historyFilters{summaryOnly: true}, 0, false)
	if err != nil || summary.TotalPages != 2 || summary.LastCursor == "" {
		t.Fatalf("old summary: %+v %v", summary, err)
	}
	checkPage(summary.LastCursor, 0, 1)
	cluster, err := a.page(ctx, "alice", "", 2, historyFilters{cluster: true, sortBy: "id", ascending: true}, 0, false)
	if err != nil || len(cluster.Jobs) != 2 || cluster.Jobs[0].Owner != "alice" || cluster.Jobs[0].ID != 1 || cluster.Jobs[1].ID != 2 || cluster.TotalPages != 2 {
		t.Fatalf("cluster: %+v %v", cluster, err)
	}
	if _, err := a.page(ctx, "alice", "", 2, historyFilters{global: true}, 0, true); err != nil {
		t.Fatal(err)
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_pages_replica_reads_total{cluster=%q} 5", cfg.clusterID))
	a.pools.pageReplica.db.Close()
	checkPage(first.NextCursor, 0, 1)
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_pages_fallbacks_total{cluster=%q} 3", cfg.clusterID))
}

func waitForStatsReplica(t *testing.T, ctx context.Context, a *historyArchive) {
	t.Helper()
	for {
		ready, err := runHistoryStats(ctx, a, func(work context.Context, db historyReader) (bool, error) {
			var standby bool
			err := db.QueryRowContext(work, "SELECT pg_is_in_recovery()").Scan(&standby)
			return standby, err
		})
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestHistoryPoolReplicaCards(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cfg := metricsConfig{driver: "postgres", clusterID: fmt.Sprintf("cards-%d", time.Now().UnixNano()), postgresDSN: os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN"), historyReadDSN: os.Getenv("AGEUI_TEST_REPORT_STANDBY_DSN")}
	if cfg.postgresDSN == "" || cfg.historyReadDSN == "" {
		t.Skip("requires disposable primary and physical standby")
	}
	a, err := openHistoryArchive(ctx, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	limits := defaultAPIConfig()
	limits.historyMax = 1
	if err = a.openPools(cfg, limits); err != nil {
		t.Fatal(err)
	}
	defer a.closePools()
	app := &application{historyArchive: a, jobs: &jobCache{}, allowClusterJobs: true}
	metrics := app.initMonitoring(backendConfig{metrics: cfg})
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	source := filepath.Join(t.TempDir(), "accounting")
	input := "q:n:g:bob:private:42:a:0:100:110:120:0:0:10\nq:n:g:alice:older:42:a:0:50:60:70:0:0:10\n"
	for i := 0; i < 20; i++ {
		input += fmt.Sprintf("q:n:g:alice:simulation:42:a:0:100:110:%d:0:0:10\n", 120+i)
	}
	ingest := func() {
		t.Helper()
		if err := os.WriteFile(source, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, source); err != nil {
			t.Fatal(err)
		}
		waitForStatsReplica(t, ctx, a)
	}
	ingest()
	search := func(query string) historyPage {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/search?scope=history&range=all&limit=1&"+query, nil).WithContext(ctx)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		var page historyPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("search: %d %s", w.Code, w.Body.String())
		}
		return page
	}
	first := search("q=42")
	if len(first.Jobs) != 1 || first.Jobs[0].Name != "simulation" || first.NextCursor == "" {
		t.Fatalf("first: %+v", first)
	}
	if page := search("q=priv"); len(page.Jobs) != 0 {
		t.Fatal("foreign job in personal search")
	}
	input += "q:n:g:alice:simulation:42:a:0:100:110:140:0:0:10\n"
	ingest()
	next := search("q=42&cursor=" + first.NextCursor)
	if len(next.Jobs) != 1 || next.Jobs[0].Name != "older" || next.SnapshotCursor != first.SnapshotCursor {
		t.Fatalf("next: %+v", next)
	}
	key := historyJobKey{42, 100}
	card := func(owner, cursor string, n int) {
		t.Helper()
		d, err := a.details(ctx, owner, key, cursor, true)
		if err != nil || len(d.Records) != n {
			t.Fatalf("card %s: %d records, %v", owner, len(d.Records), err)
		}
		for i, r := range d.Records {
			if r.RecordNumber != n-i || r.Ended != int64(119+n-i) {
				t.Fatalf("execution %d: %+v", i, r)
			}
		}
	}
	card("alice", first.SnapshotCursor, 20)
	card("alice", "", 21)
	card("bob", "", 1)
	shared, err := app.findSharedJob(ctx, jobShareKey{owner: "alice", id: 42, submitted: 100})
	if err != nil || shared == nil || shared.Ended != 140 {
		t.Fatalf("shared card: %+v %v", shared, err)
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_search_replica_reads_total{cluster=%q} 3", cfg.clusterID),
		fmt.Sprintf("ageui_history_details_replica_reads_total{cluster=%q} 4", cfg.clusterID))
	a.pools.pageReplica.db.Close()
	card("alice", "", 21) // cache hit
	if d, err := a.details(ctx, "alice", key, "", false); err != nil || len(d.Fields) == 0 {
		t.Fatalf("summary fallback: %v", err)
	}
	if page := search("q=simul"); len(page.Jobs) != 1 || page.Jobs[0].Name != "simulation" {
		t.Fatalf("search fallback: %+v", page)
	}
	requireMetrics(t, metrics, fmt.Sprintf("ageui_history_search_fallbacks_total{cluster=%q} 1", cfg.clusterID),
		fmt.Sprintf("ageui_history_details_fallbacks_total{cluster=%q} 1", cfg.clusterID))
}
