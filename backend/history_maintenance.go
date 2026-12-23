package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// Only the elected worker calls this loop. Each transaction also verifies
// the HA epoch, including transactions that only create empty partitions.
func (a *historyArchive) maintainPostgres(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var nextCheck, retryAnalysis time.Time
	for ctx.Err() == nil {
		now := time.Now().UTC()
		if a.months != nil && !now.Before(nextCheck) {
			if err := a.prepareMonths(ctx, now); err != nil {
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "history_partition_preparation_failed", "error", err)
				}
			} else {
				nextCheck = now.Add(24 * time.Hour)
			}
		}
		if a.useIndex("") && !now.Before(retryAnalysis) {
			if err := a.analyzeHistory(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "history_analyze_failed", "error", err)
				retryAnalysis = time.Now().Add(time.Hour)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *historyArchive) prepareMonths(parent context.Context, now time.Time) (err error) {
	if a.months == nil {
		return nil
	}
	if a.monitor != nil {
		defer a.monitor.observeDB("history_prepare_partitions", time.Now(), &err)
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	// The importer's map is private to the import goroutine. Recheck the
	// catalog here to repair missing future partitions without touching it.
	for i := 0; i <= 2; i++ {
		if err = a.createMonth(ctx, start.AddDate(0, i, 0)); err != nil {
			return err
		}
	}
	return nil
}

// Analyze the imported tables separately from the rollups. A large backfill
// should not delay collecting statistics for interactive history queries.
func (a *historyArchive) analyzeHistory(ctx context.Context) error {
	for _, group := range []string{"history", "rollup"} {
		if err := a.analyzeGroup(ctx, group); err != nil {
			return err
		}
	}
	return nil
}

func (a *historyArchive) analyzeGroup(parent context.Context, group string) (err error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	tx, err := workerTx(ctx, a.workerDB())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var offset int64
	err = tx.QueryRowContext(ctx, `SELECT c.committed FROM ageui_history_checkpoint c
 LEFT JOIN ageui_history_maintenance m ON m.cluster=c.cluster AND m.kind=$2
 WHERE c.cluster=$1 AND c.ready AND c.committed>0 AND c.archive_id=$3
 AND (m.analyzed_at IS NULL OR (c.committed>m.committed AND
 ((c.committed-m.committed>=1073741824 AND m.analyzed_at<=now()-interval '24 hours') OR m.analyzed_at<=now()-interval '7 days')))
 AND ($2<>'rollup' OR (
 EXISTS(SELECT 1 FROM ageui_history_rollup_state s WHERE s.cluster=c.cluster AND s.seeded AND s.tracked=c.committed)
 AND NOT EXISTS(SELECT 1 FROM ageui_history_pending p WHERE p.cluster=c.cluster)))`, a.cluster, group, postgresArchiveID).Scan(&offset)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.monitor != nil {
		defer a.monitor.observeDB("history_analyze_"+group, time.Now(), &err)
	}
	var locked bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(1741926042,2)").Scan(&locked); err != nil || !locked {
		return err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='1s'"); err != nil {
		return err
	}
	tables := "ageui_history_job,ageui_history_execution,ageui_history_daily"
	if group == "rollup" {
		tables = "ageui_history_rollup"
	} else if a.months != nil {
		tables += ",ageui_history_job_head"
	}
	if _, err = tx.ExecContext(ctx, "ANALYZE "+tables); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_history_maintenance(cluster,kind,committed,analyzed_at)
 VALUES($1,$2,$3,clock_timestamp()) ON CONFLICT(cluster,kind) DO UPDATE SET
 committed=excluded.committed,analyzed_at=excluded.analyzed_at`, a.cluster, group, offset); err != nil {
		return err
	}
	return tx.Commit()
}
