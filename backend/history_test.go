package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHistoryReadsBoundedWindowAndPagesByOwner(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounting")
	var records strings.Builder
	now := time.Now().Unix()
	const incomplete = "q:node:group:alice:incomplete:999:acct:0:1:2:3:0:0:1"
	record := func(owner string, id int, ended int64) string {
		return fmt.Sprintf("q:node:group:%s:job-%d:%d:acct:0:1:2:%d:0:0:1\n", owner, id, id, ended)
	}
	for i := 1; i <= 23; i++ {
		records.WriteString(record("alice", i, now))
		records.WriteString(record("bob", 100+i, now))
	}
	records.WriteString(record("alice", 23, now))
	records.WriteString(incomplete)
	old := record("alice", 777, 3)
	if err := os.WriteFile(file, []byte(old+records.String()), 0600); err != nil {
		t.Fatal(err)
	}
	app := &application{accountingFile: file, accountingBytes: int64(records.Len() + 8)}
	app.sessions.start("token", "alice", time.Now().Add(defaultSessionTTL))
	request := func(query string, authenticated bool, want int) historyPage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/jobs/history?"+query, nil)
		if authenticated {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
		}
		var page historyPage
		if want == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, job := range page.Jobs {
				if job.ID < 1 || job.ID > 23 {
					t.Fatalf("unexpected record: %+v", job)
				}
			}
		}
		return page
	}
	request("limit=10", false, http.StatusUnauthorized)
	request("limit=500", true, http.StatusBadRequest)
	request("page=0", true, http.StatusBadRequest)
	request("sort=unknown", true, http.StatusBadRequest)
	request("sort=id&order=other", true, http.StatusBadRequest)
	for _, tc := range []struct {
		sort  string
		first int64
	}{
		{"id", 1}, {"name", 1}, {"runtime", 1}, {"ended", 1},
	} {
		params := "sort=" + tc.sort + "&order=asc&limit=10"
		page := request(params, true, 200)
		if len(page.Jobs) != 10 || page.Jobs[0].ID != tc.first || page.NextCursor == "" {
			t.Fatalf("sort %s: %+v", tc.sort, page)
		}
		byCursor := request(params+"&cursor="+page.NextCursor, true, 200)
		byNumber := request(params+"&cursor="+page.SnapshotCursor+"&page=2", true, 200)
		if len(byCursor.Jobs) != 10 || !reflect.DeepEqual(byCursor.Jobs, byNumber.Jobs) || byCursor.Jobs[0].ID == tc.first {
			t.Fatalf("sort %s cursor mismatch", tc.sort)
		}
		if tc.sort == "id" && byCursor.Jobs[0].ID != 11 {
			t.Fatal("ID order is not numeric")
		}
		if tc.sort == "name" && page.Jobs[1].ID != 10 {
			t.Fatal("name order is not alphabetical")
		}
	}
	request("page=2&older=1", true, http.StatusBadRequest)
	request("ended_from=100&ended_before=100", true, http.StatusBadRequest)
	request("result=unknown", true, http.StatusBadRequest)
	request("cursor=123.1", true, http.StatusConflict)

	request("pagination=count&page=1", true, http.StatusBadRequest)
	stats := request(fmt.Sprintf("pagination=count&owner=bob&ended_from=%d&ended_before=%d", now, now+1), true, http.StatusOK)
	if stats.TotalJobs == nil || *stats.TotalJobs != 23 || len(stats.Jobs) != 0 || !stats.Truncated {
		t.Fatalf("unexpected daily count: %+v", stats)
	}
	first := request("limit=10&owner=bob", true, http.StatusOK)
	request("pagination=timeline&timezone=bad", true, http.StatusBadRequest)
	series := request("pagination=timeline&timezone=UTC&cursor="+url.QueryEscape(first.SnapshotCursor), true, http.StatusOK)
	if len(series.Jobs) != 0 || series.Timeline[time.Unix(now, 0).UTC().Format("2006-01")].Successful != 23 {
		t.Fatalf("timeline did not include all pages: %+v", series)
	}
	if first.Outcomes == nil || *first.Outcomes != (historyOutcomes{Successful: 23}) {
		t.Fatalf("unfiltered outcomes: %+v", first.Outcomes)
	}
	if !first.Truncated || first.TotalPages != 3 || len(first.Jobs) != 10 || first.Jobs[0].ID != 23 || first.Jobs[9].ID != 14 || first.NextCursor == "" {
		t.Fatalf("unexpected first page: %+v", first)
	}
	second := request("limit=10&cursor="+first.NextCursor, true, http.StatusOK)
	if second.TotalPages != 3 || len(second.Jobs) != 10 || second.Jobs[0].ID != 13 || second.NextCursor == "" {
		t.Fatalf("unexpected second page: %+v", second)
	}
	third := request("limit=10&cursor="+second.NextCursor, true, http.StatusOK)
	if third.TotalPages != 3 || len(third.Jobs) != 3 || third.Jobs[2].ID != 1 || third.NextCursor != "" {
		t.Fatalf("unexpected final page: %+v", third)
	}
	jump := "limit=10&cursor=" + first.SnapshotCursor + "&page="
	direct := request(jump+"3", true, http.StatusOK)
	if !reflect.DeepEqual(direct, third) {
		t.Fatalf("page 3 by number differs from page 3 by cursor: %+v, want %+v", direct, third)
	}
	request(jump+"4", true, http.StatusBadRequest)
	app.accountingBytes = int64(records.Len())
	aligned := request("limit=50", true, http.StatusOK)
	if len(aligned.Jobs) != 23 || aligned.Jobs[22].ID != 1 {
		t.Fatalf("aligned window lost its first record: %+v", aligned)
	}
}

func TestHistoryNormalizesMillisecondsAcrossReadBlocks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounting")
	const recent = "q:node:group:alice:recent:42:acct:0:1796510000000:1796510012:1796510345678:0:0:"
	const older = "q:node:group:alice:older:41:acct:0:1796500000:1796500012:1796500345:0:0:1\n"
	data := older + recent + strings.Repeat("x", historyBlockSize+9) + "\n"
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var index accountingIndex
	first, err := index.page(context.Background(), file, "alice", "", 1, defaultHistoryBytes, historyFilters{}, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Jobs) != 1 || first.Jobs[0].Ended != 1796510345 ||
		first.Jobs[0].Submitted != 1796510000 || first.Jobs[0].Started != 1796510012 ||
		first.Jobs[0].RuntimeSeconds == nil || *first.Jobs[0].RuntimeSeconds != 333 {
		t.Fatalf("unexpected normalized first page: %+v", first)
	}
	second, err := index.page(context.Background(), file, "alice", first.NextCursor, 1, defaultHistoryBytes, historyFilters{}, false, 0, 0)
	if err != nil || len(second.Jobs) != 1 || second.Jobs[0].ID != 41 || second.Jobs[0].Ended != 1796500345 ||
		second.Jobs[0].RuntimeSeconds == nil || *second.Jobs[0].RuntimeSeconds != 1 {
		t.Fatalf("unexpected next page: %+v (%v)", second, err)
	}
}

func TestAccountingWindowConfiguration(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int64
	}{
		{"", 32 << 20},
		{"4194304", 4 << 20},
		{"536870912", 512 << 20},
		{"4194303", 0},
		{"536870913", 0},
	} {
		var args []string
		if tc.value != "" {
			args = []string{"--accounting-tail-bytes", tc.value}
		}
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
		if (err != nil) != (tc.want == 0) || tc.want != 0 && cfg.accountingBytes != tc.want {
			t.Errorf("window %q: got %d (%v), want %d", tc.value, cfg.accountingBytes, err, tc.want)
		}
	}
}

func TestHistorySnapshotSurvivesAppendedRecordsAndRejectsRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "accounting")
	record := func(id int) string { return accountingFixtureRecord("alice", id) }
	initial := strings.Repeat("# filler\n", 50) + record(1) + record(2) + record(3)
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	var index accountingIndex
	read := func(cursor string) (historyPage, error) {
		return index.page(context.Background(), path, "alice", cursor, 2, int64(len(initial)-5), historyFilters{}, false, 0, 0)
	}
	first, err := read("")
	if err != nil || len(first.Jobs) != 2 || first.Jobs[0].ID != 3 || first.Jobs[1].ID != 2 || first.NextCursor == "" || first.SnapshotCursor == "" {
		t.Fatalf("first page: %+v, %v", first, err)
	}

	appended := record(2) + record(4)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(appended); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := read(first.NextCursor)
	if err != nil || len(second.Jobs) != 1 || second.Jobs[0].ID != 1 || second.NextCursor != "" {
		t.Fatalf("second page after append: %+v, %v", second, err)
	}
	direct, err := index.page(context.Background(), path, "alice", first.SnapshotCursor, 2, int64(len(initial)-5), historyFilters{}, false, 0, 2)
	if err != nil || !reflect.DeepEqual(direct, second) {
		t.Fatalf("page 2 by number after append: %+v, want %+v (%v)", direct, second, err)
	}
	back, err := read(first.SnapshotCursor)
	if err != nil || !reflect.DeepEqual(back, first) {
		t.Fatalf("back to first page: %+v, %v", back, err)
	}
	refreshed, err := read("")
	if err != nil || len(refreshed.Jobs) != 2 || refreshed.Jobs[0].ID != 4 || refreshed.Jobs[1].ID != 2 {
		t.Fatalf("fresh snapshot: %+v, %v", refreshed, err)
	}

	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(initial+appended), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(first.NextCursor); !errors.Is(err, errHistoryCursor) {
		t.Fatalf("rotated cursor: got %v, want %v", err, errHistoryCursor)
	}
	if replacement, err := read(""); err != nil || !reflect.DeepEqual(replacement.Jobs, refreshed.Jobs) {
		t.Fatalf("new snapshot after rotation: %+v, %v", replacement, err)
	}
}

func TestHistoryFiltersBeforePaginationAndAfterDeduplication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	record := func(owner, queue, node, name string, id, ended, failure, exit int) string {
		return fmt.Sprintf("%s:%s:group:%s:%s:%d:acct:0:1:2:%d:%d:%d:1\n",
			queue, node, owner, name, id, ended, failure, exit)
	}
	data := record("alice", "batch.q", "node01.example.org", "mesh-small", 1, 100, 1, 0) +
		record("alice", "batch.q", "node01.example.org", "mesh-large", 2, 120, 0, 7) +
		record("alice", "batch.q", "node01.example.org", "mesh-retry", 312, 125, 0, 1) +
		record("alice", "batch.q", "node01.example.org", "mesh-retry", 312, 130, 0, 0) +
		record("alice", "test.q", "node01.example.org", "mesh-other-queue", 4, 140, 0, 1) +
		record("alice", "batch.q", "node02.example.org", "mesh-other-node", 5, 145, 0, 1) +
		record("alice", "batch.q", "node01.example.org", "mesh-too-new", 6, 150, 0, 1) +
		record("bob", "batch.q", "node01.example.org", "mesh-private", 7, 149, 0, 1)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	values, err := url.ParseQuery("q=MESH&queue=batch&node=NODE01&ended_from=100&ended_before=150&result=error")
	if err != nil {
		t.Fatal(err)
	}
	filters, err := parseHistoryFilters(values)
	if err != nil {
		t.Fatal(err)
	}
	var index accountingIndex
	read := func(cursor string, filters historyFilters) historyPage {
		t.Helper()
		page, err := index.page(context.Background(), path, "alice", cursor, 1, defaultHistoryBytes, filters, false, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read("", filters)
	chartFilters := filters
	chartFilters.timelineZone = time.UTC
	series := read(first.SnapshotCursor, chartFilters)
	if len(series.Jobs) != 0 || len(series.Timeline) != 1 || series.Timeline["1970-01-01 00:00 +0000"] != (historyOutcomes{Failed: 2}) {
		t.Fatalf("filtered history timeline: %+v", series)
	}
	if first.Outcomes == nil || *first.Outcomes != (historyOutcomes{Failed: 2}) {
		t.Fatalf("filtered outcomes: %+v", first.Outcomes)
	}
	if len(first.Jobs) != 1 || first.Jobs[0].ID != 2 || first.NextCursor == "" {
		t.Fatalf("unexpected first filtered page: %+v", first)
	}
	second := read(first.NextCursor, filters)
	if len(second.Jobs) != 1 || second.Jobs[0].ID != 1 || second.NextCursor != "" {
		t.Fatalf("unexpected second filtered page: %+v", second)
	}
	for _, query := range []string{"312", "12"} {
		success := read("", historyFilters{query: query, result: "success"})
		if len(success.Jobs) != 1 || success.Jobs[0].ID != 312 || success.NextCursor != "" {
			t.Fatalf("unexpected ID match for %q: %+v", query, success)
		}
	}
}

func TestHistoryLoadsOlderBlocksWithoutRepeatingJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	record := func(id int) string { return accountingFixtureRecord("alice", id) }
	initial := record(1) + record(2) + record(3) + record(2) + record(4)
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	var index accountingIndex
	read := func(cursor string, older bool, want ...int64) historyPage {
		t.Helper()
		page, err := index.page(context.Background(), path, "alice", cursor, 3, int64(2*len(record(4))+8), historyFilters{}, older, 0, 0)
		var ids []int64
		for _, job := range page.Jobs {
			ids = append(ids, job.ID)
		}
		if err != nil || !reflect.DeepEqual(ids, want) {
			t.Fatalf("got %v, want %v: %v", ids, want, err)
		}
		return page
	}

	first := read("", false, 4, 2)
	if !first.Truncated || first.NextCursor != "" {
		t.Fatalf("unexpected first block: %+v", first)
	}
	older := read(first.PageCursor, true, 4, 2, 3)
	if older.NextCursor != "" {
		t.Fatalf("unexpected next page before loading the final block: %+v", older)
	}
	expanded := read(older.PageCursor, true, 4, 2, 3)
	if expanded.Truncated || expanded.NextCursor == "" {
		t.Fatalf("expected another page in the final block: %+v", expanded)
	}
	read(expanded.NextCursor, false, 1)
	read(expanded.PageCursor, false, 4, 2, 3)
	filtered, err := index.page(context.Background(), path, "alice", expanded.SnapshotCursor, 3,
		int64(2*len(record(4))+8), historyFilters{query: "1"}, false, 0, 0)
	if err != nil || len(filtered.Jobs) != 1 || filtered.Jobs[0].ID != 1 || filtered.Truncated {
		t.Fatalf("applying a filter lost the expanded history: %+v, %v", filtered, err)
	}
	read(first.PageCursor, false, 4, 2)
	read("", false, 4, 2)
}

func TestHistoryMonthAddsOlderRecordsAfterRecentPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	record := func(id, ended int) string {
		return fmt.Sprintf("q:node:group:alice:job-%d:%d:acct:0:1:2:%d:0:0:1\n", id, id, ended)
	}
	outside := record(1, 80)
	past := record(2, 90)
	data := outside + past + record(3, 100) + record(4, 99) + record(5, 120) + record(5, 121)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var idx accountingIndex
	read := func(cursor string, limit int, filters historyFilters, older bool) historyPage {
		t.Helper()
		page, err := idx.page(context.Background(), path, "alice", cursor, limit, int64(len(past)), filters, older, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	check := func(page historyPage, total int, ids ...int64) {
		t.Helper()
		actual := make([]int64, 0, len(page.Jobs))
		for _, job := range page.Jobs {
			actual = append(actual, job.ID)
		}
		if page.TotalPages != total || !reflect.DeepEqual(actual, ids) {
			t.Fatalf("got pages=%d jobs=%v, want pages=%d jobs=%v", page.TotalPages, actual, total, ids)
		}
	}
	first := read("", 1, historyFilters{}, false)
	check(first, 2, 5)
	second := read(first.NextCursor, 1, historyFilters{}, false)
	check(second, 2, 3)
	expanded := read(second.PageCursor, 1, historyFilters{}, true)
	check(expanded, 4, 3)
	third := read(expanded.NextCursor, 1, historyFilters{}, false)
	check(third, 4, 4)
	fourth := read(third.NextCursor, 1, historyFilters{}, false)
	check(fourth, 4, 2)
	final := read(fourth.PageCursor, 1, historyFilters{}, true)
	check(final, 5, 2)
	check(read(final.NextCursor, 1, historyFilters{}, false), 5, 1)
	check(read(final.SnapshotCursor, 1, historyFilters{until: 100}, false), 3, 4)
	direct, err := idx.page(context.Background(), path, "alice", final.SnapshotCursor, 1, int64(len(past)), historyFilters{until: 100}, false, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	check(direct, 3, 2)
	check(read(direct.PageCursor, 1, historyFilters{until: 100}, false), 3, 2)
	check(read(direct.NextCursor, 1, historyFilters{until: 100}, false), 3, 1)
}

func TestHistoryTimelineLocalDays(t *testing.T) {
	zone := time.FixedZone("UTC+05:45", 5*3600+45*60)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, zone)
	f := historyFilters{timelineZone: zone, from: start.Unix(), until: start.AddDate(0, 0, 3).Unix()}
	points := f.newTimeline()
	midnight := start.AddDate(0, 0, 1).Unix()
	points.add(f, midnight-1, 2, 1)
	points.add(f, midnight, 1, 0)
	if len(points) != 3 || points["2026-12-01"] != (historyOutcomes{Successful: 1, Failed: 1}) || points["2026-12-02"].Successful != 1 || points["2026-12-03"] != (historyOutcomes{}) {
		t.Fatalf("unexpected daily buckets: %+v", points)
	}
}
