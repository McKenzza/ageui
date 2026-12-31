package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryArchive(t *testing.T) {
	drivers := []metricsConfig{{driver: "none", clusterID: "test"}}
	if dsn := os.Getenv("AGEUI_TEST_HISTORY_POSTGRES_DSN"); dsn != "" {
		drivers = append(drivers, metricsConfig{driver: "postgres", postgresDSN: dsn,
			clusterID: fmt.Sprintf("test-%d", time.Now().UnixNano())})
	}
	for _, cfg := range drivers {
		t.Run(cfg.driver, func(t *testing.T) {
			testHistoryArchive(t, cfg)
		})
	}
}

func TestHistoryCalendarYears(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "accounting")
	var data strings.Builder
	for i, user := range []string{"alice", "bob", "alice"} {
		ended := time.Date(2022+i, 12, 31, 23, 30, 0, 0, time.UTC).Unix()
		fmt.Fprintf(&data, "compute.q:node:group:%s:job:%d:acct:0:%d:%d:%d:0:0:12\n", user, i+1, ended-100, ended-50, ended)
	}
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := metricsConfig{driver: "none", clusterID: "years"}
	ar, err := openHistoryArchive(ctx, cfg, filepath.Join(dir, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer ar.db.Close()
	ar.needsClusterIndex = true
	app := &application{historyArchive: ar, accountingFile: path, accountingBytes: defaultHistoryBytes, allowClusterJobs: true}
	for _, user := range []string{"alice", "bob", "empty"} {
		app.sessions.start(user, user, time.Now().Add(defaultSessionTTL))
	}
	for _, indexed := range []bool{false, true} {
		if indexed {
			if err := ar.importAccounting(ctx, path); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ user, query, want string }{
			{"alice", "", "[2022 2024]"},
			{"alice", "&timezone=Europe/Moscow", "[2023 2025]"},
			{"bob", "", "[2023]"},
			{"empty", "", "[]"},
			{"alice", "&scope=all", "[2022 2023 2024]"},
		} {
			req := httptest.NewRequest("GET", "/api/jobs/history?options=years"+tc.query, nil)
			req.AddCookie(&http.Cookie{Name: cookieName, Value: tc.user})
			w := httptest.NewRecorder()
			app.ServeHTTP(w, req)
			var out struct{ Years []int }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Years == nil || fmt.Sprint(out.Years) != tc.want {
				t.Fatalf("indexed=%v user=%s query=%s: %d %s", indexed, tc.user, tc.query, w.Code, w.Body.String())
			}
		}
	}
	// The same completion belongs to different calendar years in UTC and Moscow.
	for zone, want := range map[string]int{"UTC": 0, "Europe/Moscow": 1} {
		req := httptest.NewRequest("GET", "/api/admin/users/usage?name=alice&from=2023-01-01&until=2023-01-02&timezone="+zone, nil)
		w := httptest.NewRecorder()
		app.serveUserUsage(w, req, "bob")
		var out struct {
			Name       string
			Executions int
			Runtime    *float64 `json:"runtime_seconds"`
			Peak       *float64 `json:"peak_vmem_bytes"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Name != "alice" || out.Executions != want || out.Peak != nil || (want == 0) != (out.Runtime == nil) || (want == 1 && *out.Runtime != 12) {
			t.Fatalf("%s: %d %s", zone, w.Code, w.Body.String())
		}
	}

}

func testHistoryArchive(t *testing.T, cfg metricsConfig) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "accounting")
	out := filepath.Join(dir, "archive")
	a, err := openHistoryArchive(ctx, cfg, out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { a.db.Close() }()
	first := time.Date(2026, 1, 31, 23, 59, 0, 0, time.UTC).Unix()
	second := first + 120
	submitted := first - 90*86400
	record := func(owner, name string, ended int64, task int) string {
		fields := []string{"compute.q", "node", "group", owner, name, "912", "acct", "0",
			fmt.Sprint(submitted), fmt.Sprint(submitted), fmt.Sprint(ended), "0", "0", "12"}
		fields = append(fields, make([]string, 21)...)
		fields[34] = "4"
		fields = append(fields, fmt.Sprint(task), "42")
		return strings.Join(fields, ":") + "\n"
	}
	write := func(source string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ingest := func() {
		t.Helper()
		if err := a.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	jan, feb := record("alice", "old_name", first, 1), record("alice", "new_name", second, 2)
	bob := record("bob", "private", first, 1)
	write(bob + jan + strings.TrimSuffix(feb, "\n"))
	app := &application{historyArchive: a, accountingFile: path, accountingBytes: defaultHistoryBytes}
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	request := func(path string, want int, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: got %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	request("/api/jobs/history?scope=all", 403, nil)
	request("/api/jobs/history?scope=all&options=1", 403, nil)
	request("/api/jobs/history?scope=all&options=years", 403, nil)
	request("/api/jobs/history?options=years&timezone=Invalid/City", 400, nil)
	request("/api/jobs/history?queue_is=%00", 400, nil)
	request("/api/jobs/history?scope=invalid", 400, nil)
	app.allowClusterJobs = true
	a.needsClusterIndex = true
	var tail historyPage
	request("/api/jobs/history", 200, &tail)
	if strings.HasPrefix(tail.SnapshotCursor, archiveCursorPrefix) || tail.Import == nil || tail.Import.State != "importing" {
		t.Fatalf("tail unavailable during bootstrap: %+v", tail)
	}
	request("/api/jobs/history/report?from=2026-01-01&until=2026-03-01", 503, nil)
	for _, indexed := range []bool{false, true} {
		if indexed {
			ingest()
		}
		var result struct{ Years []int }
		request("/api/jobs/history?options=years", 200, &result)
		if fmt.Sprint(result.Years) != "[2026]" {
			t.Fatalf("years: %v", result.Years)
		}
		var options map[string][]string
		request("/api/jobs/history?options=1", 200, &options)
		if len(options["owner"]) != 0 || strings.Join(options["queue"], ",") != "compute.q" || strings.Join(options["node"], ",") != "node" {
			t.Fatalf("personal options: %+v", options)
		}
		request("/api/jobs/history?options=1&scope=all", 200, &options)
		if strings.Join(options["owner"], ",") != "alice,bob" {
			t.Fatalf("cluster options: %+v", options)
		}
		// The owners share the job ID, submission time and end time.
		filters := historyFilters{cluster: true}
		if indexed {
			first, err := a.page(ctx, "alice", "", 1, filters, 0, true)
			if err != nil || len(first.Jobs) != 1 || first.Jobs[0].Owner != "bob" || first.NextCursor == "" {
				t.Fatalf("first: %+v %v", first, err)
			}
			next, err := a.page(ctx, "alice", first.NextCursor, 1, filters, 0, true)
			if err != nil || len(next.Jobs) != 1 || next.Jobs[0].Owner != "alice" || next.PreviousCursor == "" {
				t.Fatalf("next: %+v %v", next, err)
			}
			prev, err := a.page(ctx, "alice", next.PreviousCursor, 1, filters, 0, true)
			if err != nil || len(prev.Jobs) != 1 || prev.Jobs[0].Owner != "bob" {
				t.Fatalf("previous: %+v %v", prev, err)
			}
		} else {
			tail, err := app.accounting.page(ctx, path, "alice", "", 20, defaultHistoryBytes, filters, false, 0, 0)
			if err != nil || len(tail.Jobs) != 2 || tail.Jobs[0].Owner != "alice" || tail.Jobs[1].Owner != "bob" {
				t.Fatalf("tail: %+v %v", tail, err)
			}
			if tail.DetailsCursor == "" || tail.DetailsCursor == tail.SnapshotCursor {
				t.Fatal("missing owner-specific snapshot")
			}
			request(fmt.Sprintf("/api/jobs/history/912?submission_time=%d&cursor=%s", submitted, url.QueryEscape(tail.DetailsCursor)), 200, nil)
		}
		var shared historyPage
		request("/api/jobs/history?scope=all&owner=OB", 200, &shared)
		if shared.Truncated {
			request("/api/jobs/history?scope=all&owner=OB&older=1&cursor="+url.QueryEscape(shared.PageCursor), 200, &shared)
		}
		if len(shared.Jobs) != 1 || shared.Jobs[0].Owner != "bob" {
			t.Fatalf("filtered: %+v", shared)
		}
		exact := "/api/jobs/history?scope=all&owner_is=missing&owner_is=bob&queue_is=other&queue_is=compute.q&node_is=node10&node_is=node"
		var selected historyPage
		request(exact, 200, &selected)
		if selected.Truncated {
			request(exact+"&older=1&cursor="+url.QueryEscape(selected.PageCursor), 200, &selected)
		}
		if len(selected.Jobs) != 1 || selected.Jobs[0].Owner != "bob" {
			t.Fatalf("combined selection: %+v", selected)
		}
		var counted historyPage
		request("/api/jobs/history?scope=all&owner=OB&pagination=count", 200, &counted)
		if indexed && (counted.TotalJobs == nil || *counted.TotalJobs != 1) {
			t.Fatalf("count: %+v", counted)
		}
		for _, tc := range []struct {
			query string
			want  int
		}{
			{"912", 1}, {"12", 0},
			{"912&result=success&queue=compute&node=NODE", 1}, {"912&result=error", 0}, {"912&node=other", 0},
			{"&result=success&range=all", 1}, {"&queue=compute.q&range=all", 1}, {"old&range=all&queue=other", 0},
			{"&days=36500&result=success", 1}, {"private&range=all", 0}, {"old_&range=all", 1}, {"NODE&range=all", 1}, {"compute.q&range=all", 1}, {"%25&range=all", 0},
		} {
			var search historyPage
			request("/api/search?scope=history&limit=5&q="+tc.query, 200, &search)
			if len(search.Jobs) != tc.want || (tc.want > 0 && (search.Jobs[0].Name != "old_name" || search.SnapshotCursor == "")) || search.TotalPages != 0 {
				t.Fatalf("search indexed=%v query=%s: %+v", indexed, tc.query, search)
			}
		}
	}
	for _, query := range []string{"", "q=test&limit=21", "q=test&scope=admin", "q=123&range=bad", "q=1%00", "q=42&result=unknown&days=2", "days=0", "days=36501", "days=7&range=all", "days=abc"} {
		request("/api/search?"+query, 400, nil)
	}
	var imported historyPage
	request("/api/jobs/history", 200, &imported)
	if !strings.HasPrefix(imported.SnapshotCursor, archiveCursorPrefix) {
		t.Fatalf("history did not switch to the archive: %+v", imported)
	}
	summaryURL := "/api/jobs/history?pagination=summary&cursor=" + url.QueryEscape(imported.SnapshotCursor)
	var summary historyPage
	request(summaryURL, 200, &summary)
	if len(summary.Jobs) != 0 || summary.TotalJobs == nil || *summary.TotalJobs != 1 || summary.TotalPages != 1 || summary.Outcomes == nil || *summary.Outcomes != *imported.Outcomes {
		t.Fatalf("summary: %+v", summary)
	}
	var empty historyPage
	request(summaryURL+"&q=private", 200, &empty)
	if empty.TotalJobs == nil || *empty.TotalJobs != 0 {
		t.Fatalf("filter leaked: %+v", empty)
	}
	request(summaryURL+"&page=1", 400, nil)
	request("/api/jobs/history?pagination=summary", 400, nil)
	request("/api/jobs/history?cursor="+url.QueryEscape(tail.SnapshotCursor), 200, nil)
	for _, search := range []string{"912", "12"} {
		var found historyPage
		request("/api/jobs/history?q="+search, 200, &found)
		if len(found.Jobs) != 1 || found.Jobs[0].ID != 912 {
			t.Fatalf("archive ID search %q: %+v", search, found.Jobs)
		}
	}
	var excluded historyPage
	request("/api/jobs/history?queue_is=compute&pagination=count", 200, &excluded)
	if excluded.TotalJobs == nil || *excluded.TotalJobs != 0 {
		t.Fatalf("partial queue match: %+v", excluded)
	}
	for _, test := range []struct {
		query    string
		expected int
	}{
		{"queue_is=compute", 0}, {"queue_is=batch.q&queue_is=compute.q", 1},
		{"node_is=no", 0}, {"node_is=NODE&node_is=node10&queue_is=compute.q&queue_is=other", 1},
	} {
		var rows []monthlyUsage
		request("/api/jobs/history/report?group=month&from=2026-01-01&until=2026-02-01&"+test.query, 200, &rows)
		if len(rows) != test.expected || (len(rows) > 0 && (rows[0].Jobs != 1 || rows[0].Executions != 1)) {
			t.Fatalf("report %s: %+v", test.query, rows)
		}
	}
	var noMatch historyPage
	request("/api/jobs/history?q=%25", 200, &noMatch)
	if len(noMatch.Jobs) != 0 {
		t.Fatalf("archive search treated a literal percent as a wildcard: %+v", noMatch.Jobs)
	}
	var card historyDetails
	request(fmt.Sprintf("/api/jobs/history/912?records=1&submission_time=%d&cursor=%s", submitted,
		url.QueryEscape(imported.SnapshotCursor)), 200, &card)
	if len(card.Records) != 1 {
		t.Fatalf("wrong archive card: %+v", card)
	}
	var apiStatus archiveStatus
	request("/api/jobs/history/import", 200, &apiStatus)
	if apiStatus.Percent != 100 {
		t.Fatalf("wrong progress: %+v", apiStatus)
	}
	request("/api/jobs/history/report?from=2026-01-01&until=2026-03-01", 200, nil)
	page, err := a.page(ctx, "alice", "", 20, historyFilters{query: "old_"}, 0, false)
	if err != nil || len(page.Jobs) != 1 || page.Jobs[0].Ended != first || !a.useIndex("") {
		t.Fatalf("unexpected initial page: %+v, %v", page, err)
	}
	oldCursor := page.SnapshotCursor
	if err := a.db.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = openHistoryArchive(ctx, cfg, out)
	if err != nil {
		t.Fatal(err)
	}
	write(bob + jan + feb + record("alice", "late older", first-10, 3))
	ingest()
	ingest()
	got, err := a.page(ctx, "alice", "", 20, historyFilters{}, 0, false)
	if err != nil || len(got.Jobs) != 1 || got.Jobs[0].Ended != second || got.Jobs[0].Name != "new_name" {
		t.Fatalf("unexpected current page: %+v, %v", got, err)
	}
	old, err := a.page(ctx, "alice", oldCursor, 20, historyFilters{}, 1, false)
	if err != nil || len(old.Jobs) != 1 || old.Jobs[0].Ended != first {
		t.Fatalf("old page changed: %+v, %v", old, err)
	}
	previousCard, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{912, submitted}, oldCursor, true)
	if err != nil || len(previousCard) != 1 {
		t.Fatalf("old card changed: %q, %v", previousCard, err)
	}
	lines, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{912, submitted}, got.SnapshotCursor, true)
	if err != nil || len(lines) != 3 || lines[0] != strings.TrimSuffix(feb, "\n") || lines[1] != strings.TrimSuffix(jan, "\n") {
		t.Fatalf("wrong execution records: %q, %v", lines, err)
	}
	app.historyArchive = a
	var detailed struct {
		Rows   []monthlyUsage
		Totals reportStats
	}
	request("/api/jobs/history/report?group=week&analytics=1&from=2026-01-01&until=2026-03-01", 200, &detailed)
	if len(detailed.Rows) != 1 || detailed.Rows[0].Period != "2026-01-26" || detailed.Rows[0].Stats.Success != 3 || detailed.Totals.Repeats != 0 || *detailed.Totals.Efficiency != 87.5 || *detailed.Totals.P95 != 0 {
		t.Fatalf("unexpected weekly stats: %+v", detailed)
	}
	var local []monthlyUsage
	request("/api/jobs/history/report?group=day&timezone=Europe/Moscow&from=2026-02-01&until=2026-02-02", 200, &local)
	if len(local) != 1 || local[0].Period != "2026-02-01" || local[0].Jobs != 1 || local[0].Executions != 3 {
		t.Fatalf("unexpected Moscow day: %+v", local)
	}
	request("/api/jobs/history/report?group=month&timezone=Invalid/City&from=2026-01-01&until=2026-03-01", 400, nil)
	// Three array tasks belong to one job.
	for _, filters := range []string{"", "&queue=COMPUTE", "&q=912&node=NODE&queue=compute&result=success", "&q=new_"} {
		var monthly []monthlyUsage
		request("/api/jobs/history/report?group=month&from=2026-01-01&until=2026-03-01"+filters, 200, &monthly)
		if len(monthly) != 2 || monthly[0].Month != "2026-02" || monthly[0].Jobs != 1 || monthly[0].Executions != 1 || monthly[1].Jobs != 0 || monthly[1].Executions != 2 || *monthly[1].CPUSeconds != 84 || *monthly[0].RuntimeSeconds != 12 {
			t.Fatalf("unexpected monthly report %s: %+v", filters, monthly)
		}
	}
	for _, filters := range []string{"&queue=%25", "&q=private", "&node=other", "&result=error"} {
		var monthly []monthlyUsage
		request("/api/jobs/history/report?group=month&from=2026-01-01&until=2026-03-01"+filters, 200, &monthly)
		if len(monthly) != 0 {
			t.Fatalf("unexpected filtered report %s: %+v", filters, monthly)
		}
	}
	request("/api/jobs/history/report?group=month&from=2026-01-01&until=2026-03-01&result=invalid", 400, nil)
	if private, err := collectArchiveRecords(ctx, a, "carol", historyJobKey{912, submitted}, got.SnapshotCursor, true); err != nil || len(private) != 0 {
		t.Fatalf("unowned execution exposed: %q, %v", private, err)
	}
	report, err := a.report(ctx, "alice", first-first%86400, second-second%86400+86400)
	if err != nil || len(report) != 1 || report[0].Executions != 3 || *report[0].CPUSeconds != 126 || *report[0].RuntimeSeconds != 36 {
		t.Fatalf("unexpected report: %+v, %v", report, err)
	}
	if a.postgres {
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatalf("PostgreSQL created archive directory: %v", err)
		}
	} else {
		for _, month := range []string{"2026-01", "2026-02"} {
			if files, err := filepath.Glob(filepath.Join(a.dir, month, "*.gz")); err != nil || len(files) == 0 {
				t.Fatalf("no archive blocks for %s: %v", month, err)
			}
		}
	}
	if err := a.saveActive(ctx, map[string][]job{"alice": {{ID: 10}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var saved string
	if err := a.db.QueryRow("SELECT payload FROM ageui_history_active WHERE cluster=$1 AND owner_name=$2", a.cluster, "alice").Scan(&saved); err != nil ||
		!strings.Contains(saved, `"id":10`) {
		t.Fatalf("active snapshot missing: %s, %v", saved, err)
	}
	if err := a.saveActive(ctx, map[string][]job{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Exercise the keyset boundary with multiple attempts sharing the same completion time.
	var many strings.Builder
	const count = archiveRecordBatchSize + 3
	for i := 1; i <= count; i++ {
		line := record("alice", "many", second, i)
		many.WriteString(strings.Replace(line, ":912:acct:", ":913:acct:", 1))
	}
	write(bob + jan + feb + record("alice", "late older", first-10, 3) + many.String())
	ingest()
	details, err := a.details(ctx, "alice", historyJobKey{913, submitted}, "", true)
	if err != nil || len(details.Records) != count {
		t.Fatalf("batched archive card lost executions: got %d, want %d, %v", len(details.Records), count, err)
	}
	for i, execution := range details.Records {
		if execution.TaskNumber == nil || *execution.TaskNumber != int64(count-i) || execution.RecordNumber != 1 {
			t.Fatalf("execution order changed across archive batches at row %d: %+v", i, execution)
		}
	}
	for id := 1000; id < 1053; id++ {
		line := record("alice", "page", second, 0)
		many.WriteString(strings.Replace(line, ":912:acct:", fmt.Sprintf(":%d:acct:", id), 1))
	}
	write(bob + jan + feb + record("alice", "late older", first-10, 3) + many.String())
	ingest()
	fetchPage := func(cursor string, number int, wantFirst int64, wantLength int) historyPage {
		t.Helper()
		value, err := a.page(ctx, "alice", cursor, 20, historyFilters{query: "page"}, number, true)
		if err != nil || len(value.Jobs) != wantLength || value.Jobs[0].ID != wantFirst ||
			!value.CursorPagination || value.TotalPages != 0 {
			t.Fatalf("cursor page: %+v, %v", value, err)
		}
		return value
	}
	for _, sortBy := range []string{"id", "name", "owner", "queue", "node", "task", "ended", "runtime", "exit", "failed"} {
		for _, cluster := range []bool{false, true} {
			f := historyFilters{query: "page", sortBy: sortBy, ascending: true, cluster: cluster}
			read := func(cursor string, want int64) historyPage {
				t.Helper()
				page, err := a.page(ctx, "alice", cursor, 20, f, 0, true)
				if err != nil || len(page.Jobs) == 0 || page.Jobs[0].ID != want {
					t.Fatalf("sort=%s cluster=%t cursor=%q want %d, got %+v: %v", sortBy, cluster, cursor, want, page.Jobs, err)
				}
				return page
			}
			first := read("", 1000)
			second := read(first.NextCursor, 1020)
			read(second.PreviousCursor, 1000)
			read(second.NextCursor, 1040)
		}
	}
	initial := fetchPage("", 0, 1052, 20)
	if initial.PreviousCursor != "" || initial.NextCursor == "" {
		t.Fatalf("wrong first page cursors: %+v", initial)
	}
	secondPage := fetchPage(initial.NextCursor, 0, 1032, 20)
	lastPage := fetchPage(secondPage.NextCursor, 0, 1012, 13)
	if lastPage.NextCursor != "" || lastPage.PreviousCursor == "" {
		t.Fatalf("wrong last page cursors: %+v", lastPage)
	}
	fetchPage(lastPage.PreviousCursor, 0, 1032, 20)
	fetchPage(secondPage.PreviousCursor, 0, 1052, 20)
	direct := fetchPage(initial.SnapshotCursor, 3, 1012, 13)
	fetchPage(direct.PreviousCursor, 0, 1032, 20)
	for _, want := range []int64{53, 0} {
		query := "page"
		if want == 0 {
			query = "no-such-job"
		}
		summary, err := a.page(ctx, "alice", "", 20, historyFilters{query: query, countOnly: true}, 0, false)
		if err != nil || summary.TotalJobs == nil || *summary.TotalJobs != want || len(summary.Jobs) != 0 {
			t.Fatalf("invalid count-only response: %+v, %v", summary, err)
		}
	}
	counted, err := a.page(ctx, "alice", initial.SnapshotCursor, 20, historyFilters{query: "page"}, 0, false)
	if err != nil || counted.TotalPages != 3 || counted.LastCursor == "" || counted.Outcomes == nil || *counted.Outcomes != (historyOutcomes{Successful: 53}) || initial.Outcomes != nil {
		t.Fatalf("archive count did not provide a last page cursor: %+v, %v", counted, err)
	}
	series, err := a.page(ctx, "alice", initial.SnapshotCursor, 20, historyFilters{query: "page", timelineZone: time.UTC}, 0, false)
	var total historyOutcomes
	for _, point := range series.Timeline {
		total.Successful += point.Successful
		total.Failed += point.Failed
	}
	if err != nil || len(series.Jobs) != 0 || total != *counted.Outcomes {
		t.Fatalf("invalid timeline: %+v, %v", series, err)
	}
	lastJump := fetchPage(counted.LastCursor, 0, 1012, 13)
	if lastJump.NextCursor != "" || lastJump.PreviousCursor == "" {
		t.Fatalf("last page cursor returned the wrong navigation: %+v", lastJump)
	}
	fetchPage(lastJump.PreviousCursor, 0, 1032, 20)
	if _, err := a.page(ctx, "alice", initial.SnapshotCursor, 20, historyFilters{query: "page"}, 4, true); !errors.Is(err, errHistoryPage) {
		t.Fatalf("out-of-range direct page: %v", err)
	}
	// A recycled job ID must preserve both submissions, even in reverse completion order.
	many.WriteString(strings.ReplaceAll(record("alice", "recycled", first-15, 0), fmt.Sprint(submitted), fmt.Sprint(submitted+30)))
	write(bob + jan + feb + record("alice", "late older", first-10, 3) + many.String())
	ingest()
	for _, tc := range []struct {
		q             string
		first, second int64
	}{{"912", 912, 912}, {"page", 1052, 1051}} {
		prefix := "/api/search?scope=history&range=all&limit=1&q=" + tc.q
		var one, two historyPage
		request(prefix, 200, &one)
		request(prefix+"&cursor="+url.QueryEscape(one.NextCursor), 200, &two)
		if len(one.Jobs) != 1 || len(two.Jobs) != 1 || one.Jobs[0].ID != tc.first || two.Jobs[0].ID != tc.second || one.NextCursor == "" || one.SnapshotCursor != two.SnapshotCursor || one.Jobs[0].key() == two.Jobs[0].key() {
			t.Fatalf("search pagination %s: %+v %+v", tc.q, one, two)
		}
	}
	write(jan)
	if err := a.importAccounting(ctx, path); err == nil {
		t.Fatal("accounting truncation was not detected")
	}
}

func TestHistoryArchiveMigratesSharedSQLiteIndex(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cfg := metricsConfig{driver: "sqlite", sqlitePath: filepath.Join(root, "metrics.sqlite"), clusterID: "test"}
	metricsDB, err := openDatabase(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	defer metricsDB.Close()
	directory := filepath.Join(root, "archive")
	clusterDir := filepath.Join(directory, "74657374")
	if err := makeArchiveDir(clusterDir); err != nil {
		t.Fatal(err)
	}
	legacy := &historyArchive{db: metricsDB, dir: clusterDir, cluster: cfg.clusterID}
	if err := legacy.init(ctx); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "accounting")
	original := "q:node:g:alice:old:9:acct:0:1750000000:1750000010:1750000020:0:0:10\n"
	if err := os.WriteFile(source, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := legacy.importAccounting(ctx, source); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		a, err := openHistoryArchive(ctx, cfg, directory)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, source); err != nil {
			a.db.Close()
			t.Fatal(err)
		}
		rows, err := collectArchiveRecords(ctx, a, "alice", historyJobKey{9, 1750000000}, "", true)
		if err != nil || len(rows) != 1 || rows[0]+"\n" != original {
			a.db.Close()
			t.Fatalf("migrated card: %q, %v", rows, err)
		}
		tx, err := a.db.BeginTx(ctx, nil)
		if err != nil {
			a.db.Close()
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ageui_history_checkpoint SET updated=updated+1"); err != nil {
			tx.Rollback()
			a.db.Close()
			t.Fatal(err)
		}
		writeCtx, cancel := context.WithTimeout(ctx, time.Second)
		_, err = metricsDB.ExecContext(writeCtx, "CREATE TABLE IF NOT EXISTS unrelated_metrics (value INTEGER)")
		cancel()
		tx.Rollback()
		a.db.Close()
		if err != nil {
			t.Fatalf("metrics were blocked by an open archive write transaction: %v", err)
		}
	}
}

func collectArchiveRecords(ctx context.Context, a *historyArchive, owner string, key historyJobKey, cursor string, all bool) ([]string, error) {
	var lines []string
	snapshot, err := a.snapshot(ctx, cursor)
	if err != nil {
		return nil, err
	}
	err = a.visitSnapshot(ctx, a.db, owner, key, snapshot, all, func(line string, _ historyJob) {
		lines = append(lines, line)
	})
	return lines, err
}

func TestArchiveEscapedBinding(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "accounting")
	a, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "test"}, filepath.Join(dir, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	cols := make([]string, 55)
	copy(cols, strings.Split("all.q:node:group:alice:bash:912:sge:4294967277:1797437453478:1797437454015:1797437561135:0:0:107.120", ":"))
	cols[39] = "-binding explicit 0 0 0 0 explicit\xff3,31"
	cols[51] = "qrsh -binding set explicit\xff3,31 /bin/bash"
	line := strings.Join(cols, ":") + "\n"
	bad := strings.Replace(line, "alice", "al\xffice", 1) + strings.Replace(line, "/bin", "/\xfe", 1) + strings.Replace(line, "/bin", "/\x00", 1)
	for _, data := range []string{bad, bad + line, bad + line} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	page, err := a.page(ctx, "alice", "", 10, historyFilters{query: "912"}, 0, true)
	if err != nil || len(page.Jobs) != 1 {
		t.Fatalf("search: %+v, %v", page, err)
	}
	var count, position int
	if err := a.db.QueryRow("SELECT COUNT(*), MIN(position) FROM ageui_history_execution").Scan(&count, &position); err != nil || count != 1 || position != len(bad) {
		t.Fatalf("count=%d position=%d err=%v", count, position, err)
	}
	details, err := a.details(ctx, "alice", page.Jobs[0].key(), page.SnapshotCursor, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range details.Fields {
		if field.Name == "submit_cmd" && field.Value == "qrsh -binding set explicit:3,31 /bin/bash" {
			return
		}
	}
	t.Fatalf("missing decoded command: %+v", details.Fields)
}

func BenchmarkHistoryCard(b *testing.B) {
	ctx := context.Background()
	dir := b.TempDir()
	a, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "test"}, filepath.Join(dir, "archive"))
	if err != nil {
		b.Fatal(err)
	}
	defer a.db.Close()
	path := filepath.Join(dir, "accounting")
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	// Each import adds a separate block with one ordinary job and 256 array tasks.
	padding := strings.Repeat("x", 12<<10)
	for batch := 0; batch < 12; batch++ {
		for task := 0; task <= 256; task++ {
			id := 1
			if task == 0 {
				id = 2 + batch
			}
			if _, err := fmt.Fprintf(f, "q:host:group:alice:job:%d:acct:0:1700000000:1700000001:%d:0:0:1%s%d:1:0:0:%s\n", id, 1700000002+batch, strings.Repeat(":", 22), batch*256+task, padding); err != nil {
				b.Fatal(err)
			}
		}
		if err := a.importAccounting(ctx, path); err != nil {
			b.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		id      int64
		records int
	}{
		{"single/full", 2, 1}, {"single/summary", 2, 0}, {"array/full", 1, 3072}, {"array/summary", 1, 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				d, err := a.details(ctx, "alice", historyJobKey{tc.id, 1700000000}, "", tc.records > 0)
				if err != nil || len(d.Fields) == 0 || len(d.Records) != tc.records {
					b.Fatalf("records=%d err=%v", len(d.Records), err)
				}
			}
		})
	}
}

func TestArchiveSingleRecordIntegrity(t *testing.T) {
	a := historyArchive{dir: t.TempDir()}
	path, err := a.writeBlock("2026-01", []byte("first\nsecond\nlast\n"))
	if err != nil {
		t.Fatal(err)
	}
	ref := archiveRecordRef{offset: 6, length: 6}
	if data, err := a.readBlock(path, &ref); err != nil || string(data) != "second\n" {
		t.Fatalf("got %q, %v", data, err)
	}
	for _, bad := range []archiveRecordRef{{offset: -1, length: 1}, {length: 1 << 60}, {offset: 1 << 60, length: 5}, {offset: 15, length: 6}} {
		if _, err := a.readBlock(path, &bad); err == nil {
			t.Fatalf("accepted invalid reference %+v", bad)
		}
	}
	file := filepath.Join(a.dir, path)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 1
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.readBlock(path, &ref); err == nil {
		t.Fatal("ignored gzip checksum failure after selected line")
	}
}

func TestHistoryIndexedFilterPredicates(t *testing.T) {
	for _, tc := range []struct {
		query, result string
		numeric       bool
	}{
		{"12", "error", true}, {"012", "success", true}, {"12a", "error", false}, {"%_!", "success", false}, {"задача", "error", false},
	} {
		where, args := applyHistoryFilters("WHERE cluster=$1", []any{"test"}, historyFilters{query: tc.query, result: tc.result, from: 123})
		if strings.Contains(where, "CAST(job_id AS TEXT)") != tc.numeric || !strings.Contains(where, "name_search LIKE") || args[len(args)-1] != int64(123) {
			t.Fatalf("unexpected predicate for %q: %s %v", tc.query, where, args)
		}
		if (tc.result == "error" && !strings.Contains(where, " AND failed")) || (tc.result == "success" && !strings.Contains(where, " AND NOT failed")) {
			t.Fatalf("failure predicate: %s", where)
		}
	}
}

func TestUserUsage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "usage"}, filepath.Join(dir, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	path := filepath.Join(dir, "accounting")
	var data strings.Builder
	for i, end := range []int{999, 1000, 1001, 1002, 1003} {
		fields := strings.Split(fmt.Sprintf("q:n:g:alice:job:1:a:0:100:200:%d:0:0:120", end), ":")
		fields = append(fields, make([]string, 43-len(fields))...)
		fields[34], fields[35], fields[36], fields[42] = "2", fmt.Sprint(i), "60", fmt.Sprint(end)
		if i == 2 {
			fields[3] = "bob"
		}
		if i == 3 {
			fields[34], fields[42] = "", ""
		}
		data.WriteString(strings.Join(fields, ":") + "\n")
	}
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.importAccounting(ctx, path); err != nil {
		t.Fatal(err)
	}
	f := historyFilters{from: 1000, until: 1003}
	u, err := a.userUsage(ctx, "alice", f)
	if err != nil || u.executions != 2 || *u.cpu != 120 || *u.runtime != 240 || *u.slots != 240 || *u.peak != 1000 {
		t.Fatalf("usage %+v: %v", u, err)
	}
	empty, err := a.userUsage(ctx, "missing", f)
	if err != nil || empty != (intervalUsage{}) {
		t.Fatalf("empty %+v: %v", empty, err)
	}
}
