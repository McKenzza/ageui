package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

//go:embed migrations/history_rollups.sql
var historyRollupSQL string

// Invalidate affected hours in the same transaction as the checkpoint.
// A gap (e.g. an older writer) forces a full rebuild before using rollups.
func (a *historyArchive) trackRollups(ctx context.Context, tx *sql.Tx, prev, next int64, rows []archivedExecution) error {
	seen := map[int64]bool{}
	var hours pq.Int64Array
	for _, r := range rows {
		h := r.job.Ended - r.job.Ended%3600
		if !seen[h] {
			hours = append(hours, h)
			seen[h] = true
		}
	}
	_, err := tx.ExecContext(ctx, `WITH pending AS (
 INSERT INTO ageui_history_pending(cluster,hour_start,revision) SELECT $1,unnest($4::bigint[]),$3::bigint
 ON CONFLICT(cluster,hour_start) DO UPDATE SET revision=excluded.revision)
 INSERT INTO ageui_history_rollup_state AS s SELECT $1,$3,$2::bigint=0
 ON CONFLICT(cluster) DO UPDATE SET tracked=$3,seeded=s.seeded AND s.tracked=$2`, a.cluster, prev, next, hours)
	return err
}

func (a *historyArchive) maintainRollups(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	indexed := false
	for ctx.Err() == nil {
		if a.useIndex("") {
			var err error
			if !indexed {
				// These small range indexes serve the worker even with personal visibility.
				suffix := "_rollup_time"
				if a.months != nil {
					suffix += "_partitioned"
				}
				for _, table := range []string{"ageui_history_execution", "ageui_history_job"} {
					_, err = a.workerDB().ExecContext(ctx, "CREATE INDEX IF NOT EXISTS "+table+suffix+" ON "+table+" USING brin(ended)")
					if err != nil {
						break
					}
				}
				indexed = err == nil
			}
			if err == nil {
				var more bool
				more, err = a.refreshRollups(ctx)
				if err == nil && more {
					continue
				}
			}
			if err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "history_rollup_failed", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Process one UTC day per transaction. Rebuild only the affected hour range
// within it. Only acknowledge revisions seen before the read, so an import
// can keep writing without waiting for the worker or losing invalidations.
func (a *historyArchive) refreshRollups(ctx context.Context) (more bool, opErr error) {
	start := time.Now()
	if a.monitor != nil {
		defer func() {
			if more || opErr != nil {
				a.monitor.observeDB("history_rollup", start, &opErr)
			}
		}()
	}
	tx, err := workerTx(ctx, a.workerDB())
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var committed, tracked int64
	var seeded bool
	err = tx.QueryRowContext(ctx, `SELECT committed,COALESCE(tracked,-1),COALESCE(seeded,false)
 FROM ageui_history_checkpoint LEFT JOIN ageui_history_rollup_state USING(cluster)
 WHERE cluster=$1 AND ready AND archive_id=$2`, a.cluster, postgresArchiveID).Scan(&committed, &tracked, &seeded)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if tracked != committed {
		// Register the baseline in a short transaction. The long scan can then
		// overlap new imports, which enqueue their own changes and advance tracked.
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_history_rollup_state
    SELECT cluster,committed,false FROM ageui_history_checkpoint WHERE cluster=$1 FOR UPDATE
    ON CONFLICT(cluster) DO UPDATE SET tracked=excluded.tracked,seeded=false`, a.cluster)
		if err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	if !seeded {
		if _, err = tx.ExecContext(ctx, `DELETE FROM ageui_history_rollup WHERE cluster=$1`, a.cluster); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_history_pending(cluster,hour_start,revision)
    SELECT DISTINCT cluster,ended-ended%3600,0 FROM ageui_history_execution WHERE cluster=$1 ON CONFLICT DO NOTHING`, a.cluster); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE ageui_history_rollup_state SET seeded=true WHERE cluster=$1`, a.cluster); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var from, until int64
	err = tx.QueryRowContext(ctx, `WITH first AS (SELECT hour_start AS h FROM ageui_history_pending
 WHERE cluster=$1 AND revision<=$2 ORDER BY hour_start LIMIT 1)
 SELECT h,max(hour_start)+3600 FROM ageui_history_pending,first
 WHERE cluster=$1 AND revision<=$2 AND hour_start>=h AND hour_start<h-h%86400+86400 GROUP BY h`, a.cluster, committed).Scan(&from, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	day := from - from%86400
	if err = a.rebuildIntervals(ctx, tx, from, until); err != nil {
		return false, err
	}
	d := time.Unix(day, 0).UTC()
	month := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
	for _, r := range []struct {
		source, grain string
		from, until   int64
	}{
		{"interval", "day", day, day + 86400}, {"day", "month", month.Unix(), month.AddDate(0, 1, 0).Unix()},
	} {
		if _, err = tx.ExecContext(ctx, "DELETE FROM ageui_history_rollup WHERE cluster=$1 AND grain=$2 AND started=$3", a.cluster, r.grain, r.from); err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_history_rollup
  SELECT cluster,$2,$3,owner_name,queue_name,node_name,sum(jobs),sum(failed),sum(executions),
  sum(runtime_seconds),sum(cpu_seconds),sum(slot_seconds),sum(wait_seconds),sum(wait_count),max(peak_vmem)
  FROM ageui_history_rollup WHERE cluster=$1 AND grain=$4 AND started>=$3 AND started<$5
  GROUP BY cluster,owner_name,queue_name,node_name`, a.cluster, r.grain, r.from, r.source, r.until)
		if err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_history_month_revision AS m(cluster,month_start,revision)
 VALUES($1,$2,1) ON CONFLICT(cluster,month_start) DO UPDATE SET revision=m.revision+1`, a.cluster, month.Unix()); err != nil {
		return false, err
	}
	return true, a.publishRollups(ctx, tx, from, until, committed)
}

func (a *historyArchive) publishRollups(ctx context.Context, tx *sql.Tx, from, until, committed int64) error {
	// Skip rows being updated by the importer. Leaving an hour pending is safe.
	if _, err := tx.ExecContext(ctx, `DELETE FROM ageui_history_pending WHERE cluster=$1 AND hour_start IN (
 SELECT hour_start FROM ageui_history_pending WHERE cluster=$1 AND hour_start >= $2
 AND hour_start < $3 AND revision<=$4 FOR UPDATE SKIP LOCKED)`, a.cluster, from, until, committed); err != nil {
		return err
	}
	return tx.Commit()
}

type intervalKey struct {
	start              int64
	owner, queue, node string
}
type intervalUsage struct {
	jobs, failed, executions, waitCount int64
	runtime, cpu, slots, wait, peak     *float64
}

func addSeconds(dst **float64, value *float64) {
	if value != nil {
		if *dst == nil {
			*dst = new(float64)
		}
		**dst += *value
	}
}

func (a *historyArchive) rebuildIntervals(ctx context.Context, tx *sql.Tx, from, until int64) error {
	args := []any{a.cluster, from, until}
	_, err := tx.ExecContext(ctx, `DELETE FROM ageui_history_rollup WHERE cluster=$1 AND grain='interval' AND started>=$2 AND started<$3`, args...)
	if err != nil {
		return err
	}
	groups := map[intervalKey]*intervalUsage{}
	rows, err := tx.QueryContext(ctx, `SELECT ended-ended%900,owner_name,payload::json->>'queue',node_search,COUNT(*),COUNT(*) FILTER(WHERE failed)
 FROM ageui_history_job WHERE cluster=$1 AND ended>=$2 AND ended<$3 AND valid_until IS NULL GROUP BY 1,2,3,4`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k intervalKey
		var u intervalUsage
		if err = rows.Scan(&k.start, &k.owner, &k.queue, &k.node, &u.jobs, &u.failed); err != nil {
			rows.Close()
			return err
		}
		groups[k] = &u
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT raw_record FROM ageui_history_execution WHERE cluster=$1 AND ended>=$2 AND ended<$3`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		fields := strings.SplitN(strings.TrimSuffix(raw, "\n"), ":", 44)
		job, owner, ok := parseAccountingFields(fields)
		if !ok {
			return errors.New("invalid execution in history rollup")
		}
		k := intervalKey{job.Ended - job.Ended%900, owner, job.Queue, strings.ToLower(job.Node)}
		u := groups[k]
		// Do not retain the entire accounting line through substring map keys.
		if u == nil {
			u = &intervalUsage{}
			k.owner = strings.Clone(k.owner)
			k.node = strings.Clone(k.node)
			k.queue = strings.Clone(k.queue)
			groups[k] = u
		}
		u.observeExecution(job, fields)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, pq.CopyIn("ageui_history_rollup", "cluster", "grain", "started", "owner_name", "queue_name", "node_name", "jobs", "failed", "executions", "runtime_seconds", "cpu_seconds", "slot_seconds", "wait_seconds", "wait_count", "peak_vmem"))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, u := range groups {
		if _, err = stmt.ExecContext(ctx, a.cluster, "interval", k.start, k.owner, k.queue, k.node, u.jobs, u.failed, u.executions, u.runtime, u.cpu, u.slots, u.wait, u.waitCount, u.peak); err != nil {
			return err
		}
	}
	_, err = stmt.ExecContext(ctx)
	return err
}

func (u *intervalUsage) observeExecution(job historyJob, fields []string) {
	u.executions++
	runtime := accountingRuntime(fields, job)
	addSeconds(&u.runtime, runtime)
	addSeconds(&u.cpu, accountingCPU(fields))
	if len(fields) > 34 && runtime != nil {
		if slots, e := strconv.ParseInt(fields[34], 10, 32); e == nil && slots > 0 {
			seconds := float64(slots) * *runtime
			addSeconds(&u.slots, &seconds)
		}
	}
	if job.Submitted > 0 && job.Started >= job.Submitted && job.Started <= job.Ended {
		wait := float64(job.Started - job.Submitted)
		addSeconds(&u.wait, &wait)
		u.waitCount++
	}
	if len(fields) > 42 {
		if peak, e := strconv.ParseFloat(strings.TrimSpace(fields[42]), 64); e == nil && peak >= 0 && !math.IsInf(peak, 0) && (u.peak == nil || peak > *u.peak) {
			u.peak = &peak
		}
	}
}
