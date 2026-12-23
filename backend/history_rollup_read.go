package main

import (
	"context"
	"database/sql"
	"time"
)

// Check freshness inside the same repeatable-read transaction as the aggregate.
// Pending hours outside this range cannot affect the selected buckets.
func (a *historyArchive) rollupsReady(ctx context.Context, tx *sql.Tx, f historyFilters, end int64) (bool, error) {
	var ready bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM ageui_history_checkpoint c JOIN ageui_history_rollup_state s USING(cluster)
 WHERE c.cluster=$1 AND c.ready AND s.seeded AND c.committed=s.tracked AND ($2::bigint=-1 OR c.committed=$2)
 AND NOT EXISTS (SELECT 1 FROM ageui_history_pending p WHERE p.cluster=c.cluster
 AND p.hour_start+3600>$3 AND ($4::bigint=0 OR p.hour_start<$4)))`, a.cluster, end, f.from, f.until).Scan(&ready)
	return ready, err
}

func (f historyFilters) canRollup() bool {
	return f.from%900 == 0 && f.until%900 == 0 && f.query == "" && f.search == "" && f.exactID == 0
}

func rollupGrain(f historyFilters, month, hour bool, loc *time.Location) string {
	if hour || loc != time.UTC || f.from%86400 != 0 || f.until%86400 != 0 {
		return "interval"
	}
	if month && time.Unix(f.from, 0).UTC().Day() == 1 && time.Unix(f.until, 0).UTC().Day() == 1 {
		return "month"
	}
	return "day"
}

// Count jobs by their latest completion, independently of execution metrics.
func (a *historyArchive) rollupJobs(ctx context.Context, db historyStatsReader, owner string, end int64, f historyFilters) (historySummary, historyTimeline, bool, error) {
	var s historySummary
	if !a.postgres || !f.canRollup() {
		return s, nil, false, nil
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return s, nil, false, err
	}
	defer tx.Rollback()
	if ok, err := a.rollupsReady(ctx, tx, f, end); err != nil || !ok {
		return s, nil, false, err
	}
	var points historyTimeline
	bucket := "0::bigint"
	grain := rollupGrain(f, true, false, time.UTC)
	if f.timelineZone != nil {
		points = f.newTimeline()
		bucket = "ended"
		grain = rollupGrain(f, f.timelineLayout() == "2006-01", f.timelineLayout() == "2006-01-02 15:00 -0700", f.timelineZone)
	}
	totals := "SUM(jobs),SUM(failed)"
	switch f.result {
	case "error":
		totals = "SUM(failed),SUM(failed)"
	case "success":
		totals = "SUM(jobs-failed),0::bigint"
	}
	f.result = ""
	where := ` FROM (SELECT started AS ended, owner_name, lower(queue_name) AS queue_search,
 node_name AS node_search,jobs,failed FROM ageui_history_rollup WHERE cluster=$1 AND grain=$2) r WHERE jobs>0`
	args := []any{a.cluster, grain}
	if !f.cluster {
		where, args = historyCondition(where, args, " AND owner_name=%s", owner)
	}
	where, args = applyHistoryFilters(where, args, f)
	rows, err := tx.QueryContext(ctx, "SELECT "+bucket+","+totals+where+" GROUP BY 1", args...)
	if err != nil {
		return s, nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var at, count, failed int64
		if err := rows.Scan(&at, &count, &failed); err != nil {
			return s, nil, false, err
		}
		s.Total += count
		s.Failed += failed
		if points != nil && count != 0 {
			points.add(f, at, count, failed)
		}
	}
	return s, points, true, rows.Err()
}

type rollupUsage struct {
	Successful  int64    `json:"successful"`
	Failed      int64    `json:"failed"`
	SlotHours   *float64 `json:"slot_hours"`
	WaitSeconds *float64 `json:"wait_seconds"`
	WaitCount   int64    `json:"wait_count"`
	PeakVMEM    *float64 `json:"peak_vmem_bytes"`
}

func (a *historyArchive) rollupReport(ctx context.Context, tx *sql.Tx, b usageBuckets, owner string, f historyFilters) (bool, error) {
	// Execution filters on a job's latest node or status require the original
	// join: a retry may have run on a different node, queue or day.
	if !a.postgres || b.analysis != nil || !f.canRollup() || f.node != "" || len(f.nodes) != 0 || f.result != "" {
		return false, nil
	}
	if ok, err := a.rollupsReady(ctx, tx, f, -1); err != nil || !ok {
		return false, err
	}
	grain := rollupGrain(f, b.group == "month", false, b.location)
	rows, err := tx.QueryContext(ctx, `SELECT started,queue_name,SUM(jobs),SUM(failed),SUM(executions),
 SUM(runtime_seconds),SUM(cpu_seconds),SUM(slot_seconds)/3600,SUM(wait_seconds),SUM(wait_count),MAX(peak_vmem)
 FROM ageui_history_rollup WHERE cluster=$1 AND owner_name=$2 AND grain=$3 AND started>=$4 AND started<$5
 GROUP BY 1,2`, a.cluster, owner, grain, f.from, f.until)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var q string
		var u intervalUsage
		if err := rows.Scan(&at, &q, &u.jobs, &u.failed, &u.executions, &u.runtime, &u.cpu, &u.slots, &u.wait, &u.waitCount, &u.peak); err != nil {
			return false, err
		}
		if !f.matchesQueue(q) {
			continue
		}
		row := b.bucket(at, q)
		row.Jobs += u.jobs
		row.add(u.executions, u.runtime, u.cpu)
		if row.Usage == nil {
			row.Usage = &rollupUsage{}
		}
		r := row.Usage
		r.Successful += u.jobs - u.failed
		r.Failed += u.failed
		r.WaitCount += u.waitCount
		addSeconds(&r.WaitSeconds, u.wait)
		addSeconds(&r.SlotHours, u.slots)
		if u.peak != nil && (r.PeakVMEM == nil || *u.peak > *r.PeakVMEM) {
			r.PeakVMEM = u.peak
		}
	}
	return true, rows.Err()
}
