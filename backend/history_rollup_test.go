package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryRollups(t *testing.T) {
	ctx := context.Background()
	db := partitionTestDB(t)
	a := &historyArchive{db: db, cluster: "roll", postgres: true}
	if err := a.init(ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "accounting")
	var contents string
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix()
	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	mar := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Unix()
	add := func(id int, owner, queue, node string, ended int64, status int) {
		fields := strings.Split(fmt.Sprintf("%s:%s:g:%s:job:%d:a:0:%d:%d:%d:0:%d:120", queue, node, owner, id, jan, jan+15, ended, status), ":")
		fields = append(fields, make([]string, 43-len(fields))...)
		fields[34], fields[36], fields[42] = "3", "50", "4096"
		contents += strings.Join(fields, ":") + "\n"
	}
	ingest := func() {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.importAccounting(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	refresh := func() {
		t.Helper()
		for i := 0; i < 8; i++ {
			more, err := a.refreshRollups(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				return
			}
		}
		t.Fatal("pending rollups")
	}
	f := historyFilters{from: jan, until: mar}
	report := func(loc *time.Location) []monthlyUsage {
		t.Helper()
		rows, err := a.periodReport(ctx, "alice", f, "month", nil, loc)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	add(1, "alice", "Q", "N1", feb-600, 1)
	add(2, "alice", "Q", "N1", feb-600, 0)
	add(3, "bob", "Q", "N1", feb-600, 0)
	ingest()
	old := int64(len(contents))
	if rows := report(time.UTC); len(rows) != 1 || rows[0].Usage != nil || rows[0].Jobs != 2 {
		t.Fatalf("pending: %+v", rows)
	}
	refresh()
	if rows := report(time.UTC); len(rows) != 1 || rows[0].Usage == nil || rows[0].Usage.Failed != 1 {
		t.Fatalf("initial: %+v", rows)
	}
	add(1, "alice", "B", "N2", feb+600, 0)
	add(1, "alice", "Q", "N1", feb-3601, 1)
	ingest()
	checkUsage := func() {
		t.Helper()
		u, err := a.userUsage(ctx, "alice", historyFilters{from: jan, until: feb})
		if err != nil || u.executions != 3 || *u.runtime != 360 || *u.cpu != 150 || *u.slots != 1080 || *u.peak != 4096 {
			t.Fatalf("usage %+v: %v", u, err)
		}
	}
	checkUsage()
	end := int64(len(contents))
	if rows := report(time.UTC); len(rows) != 2 || rows[0].Usage != nil {
		t.Fatalf("stale: %+v", rows)
	}
	check := func() {
		checkUsage()
		t.Helper()
		rows := report(time.UTC)
		if len(rows) != 2 || rows[0].Jobs != 1 || rows[1].Jobs != 1 || rows[1].Executions != 3 || *rows[1].CPUSeconds != 150 || *rows[1].RuntimeSeconds != 360 {
			t.Fatalf("retry: %+v", rows)
		}
		u := rows[1].Usage
		if u == nil || u.Successful != 1 || u.Failed != 0 || *u.SlotHours != 0.3 || *u.WaitSeconds != 45 || u.WaitCount != 3 || *u.PeakVMEM != 4096 {
			t.Fatalf("usage: %+v", u)
		}
		for _, tc := range []struct {
			filter        historyFilters
			total, failed int64
		}{
			{f, 2, 0}, {historyFilters{cluster: true}, 3, 0}, {historyFilters{cluster: true, owners: []string{"bob"}}, 1, 0},
			{historyFilters{result: "error"}, 0, 0}, {historyFilters{result: "success", queues: []string{"q"}, nodes: []string{"n1"}}, 1, 0},
		} {
			s, _, ok, err := a.rollupJobs(ctx, a.statsDB(), "alice", end, tc.filter)
			if !ok || err != nil || s.Total != tc.total || s.Failed != tc.failed {
				t.Fatalf("summary %+v: %+v %v %v", tc, s, ok, err)
			}
		}
		zone := time.FixedZone("MSK", 10800)
		local := report(zone)
		if len(local) != 2 || local[1].Period != "2026-02" || local[1].Usage == nil {
			t.Fatalf("zone: %+v", local)
		}
		tf := historyFilters{from: feb - 86400, until: feb + 86400, timelineZone: zone}
		_, points, ok, err := a.rollupJobs(ctx, a.statsDB(), "alice", end, tf)
		if !ok || err != nil || points["2026-02-01"].Successful != 2 {
			t.Fatalf("timeline: %+v %v", points, err)
		}
		if _, _, ok, err := a.rollupJobs(ctx, a.statsDB(), "alice", old, f); ok || err != nil {
			t.Fatalf("old snapshot: %v %v", ok, err)
		}
	}
	refresh()
	check()
	if _, err := db.Exec("DELETE FROM ageui_history_rollup_state"); err != nil {
		t.Fatal(err)
	}
	refresh()
	check()
	// Stop after reading the hour, then commit another execution in a second
	// connection before the first transaction acknowledges its revision.
	add(4, "alice", "B", "N2", feb+700, 1)
	ingest()
	revision := int64(len(contents))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = a.rebuildIntervals(ctx, tx, feb, feb+3600); err != nil {
		t.Fatal(err)
	}
	add(5, "alice", "B", "N2", feb+800, 0)
	ingest()
	if err = a.publishRollups(ctx, tx, feb, feb+3600, revision); err != nil {
		t.Fatal(err)
	}
	if rows := report(time.UTC); len(rows) != 2 || rows[0].Usage != nil || rows[0].Jobs != 3 {
		t.Fatalf("concurrent import lost: %+v", rows)
	}
	refresh()
	if rows := report(time.UTC); len(rows) != 2 || rows[0].Usage == nil || rows[0].Jobs != 3 || rows[0].Usage.Failed != 1 {
		t.Fatalf("refresh after concurrent import: %+v", rows)
	}
	oldPage, err := a.page(ctx, "alice", archiveCursor(old, 0), 20, historyFilters{summaryOnly: true}, 0, false)
	if err != nil || oldPage.Outcomes == nil || oldPage.Outcomes.Failed != 1 || oldPage.Outcomes.Successful != 1 {
		t.Fatalf("snapshot fallback: %+v %v", oldPage, err)
	}
	for _, filter := range []historyFilters{{query: "job"}, {from: jan + 1}, {exactID: 1}} {
		if _, _, ok, err := a.rollupJobs(ctx, a.statsDB(), "alice", int64(len(contents)), filter); err != nil || ok {
			t.Fatalf("unsupported filter: %+v %v", filter, err)
		}
	}
}

// Compare the same snapshot with and without precomputed data. Use a single
// owner with many executions per interval, and bypass the minute-long cache.
func BenchmarkHistoryPostgresRollups(b *testing.B) {
	ctx := context.Background()
	db := partitionTestDB(b)
	a := &historyArchive{db: db, cluster: "bench", postgres: true}
	if err := a.init(ctx); err != nil {
		b.Fatal(err)
	}
	var data strings.Builder
	const count = 20000
	const start = 1704067200
	for i := 0; i < count; i++ {
		end := start + int64(i*4)
		fmt.Fprintf(&data, "batch.q:node%d:group:alice:job%d:%d:acct:0:%d:%d:%d:0:%d:10\n", i%10, i, i+1, end-60, end-10, end, i%9)
	}
	path := filepath.Join(b.TempDir(), "accounting")
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		b.Fatal(err)
	}
	if err := a.importAccounting(ctx, path); err != nil {
		b.Fatal(err)
	}
	f := historyFilters{from: start, until: start + 31*86400}
	for _, mode := range []string{"direct", "rollup", "cached"} {
		a.cache.clearForBenchmark()
		if mode == "rollup" {
			more, err := a.refreshRollups(ctx)
			if !more || err != nil {
				b.Fatalf("refresh: %t %v", more, err)
			}
		}
		b.Run(mode+"/report", func(b *testing.B) {
			for b.Loop() {
				if mode == "cached" {
					if _, err := a.cachedReport(ctx, "alice", "month", f, false, time.UTC); err != nil {
						b.Fatal(err)
					}
					continue
				}
				rows, err := a.periodReport(ctx, "alice", f, "month", nil, time.UTC)
				if err != nil || len(rows) != 1 || rows[0].Jobs != count || rows[0].Executions != count || (rows[0].Usage != nil) != (mode == "rollup") {
					b.Fatalf("report: %+v %v", rows, err)
				}
			}
		})
		b.Run(mode+"/timeline", func(b *testing.B) {
			tf := f
			tf.timelineZone = time.UTC
			for b.Loop() {
				if mode != "cached" {
					a.cache.clearForBenchmark()
				}
				page, err := a.page(ctx, "alice", "", 20, tf, 0, false)
				if err != nil || page.Timeline["2024-01-01"].Successful != 2223 {
					b.Fatalf("timeline: %+v %v", page.Timeline, err)
				}
			}
		})
	}
}
