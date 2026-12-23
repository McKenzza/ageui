package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

//go:embed migrations/history_partitions.sql
var historyPartitionsSQL string

// Only new installations create partitioned tables during startup. Converting
// an existing index requires an explicit maintenance window and a second copy.
func (a *historyArchive) initPartitions(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926042, 1)"); err != nil {
		return err
	}
	var jobs, executions string
	if err := tx.QueryRowContext(ctx, `SELECT
  COALESCE((SELECT relkind::text FROM pg_class WHERE oid=to_regclass('ageui_history_job')), ''),
  COALESCE((SELECT relkind::text FROM pg_class WHERE oid=to_regclass('ageui_history_execution')), '')`).Scan(&jobs, &executions); err != nil {
		return err
	}
	switch {
	case jobs == "" && executions == "":
		if _, err := tx.ExecContext(ctx, historyPartitionsSQL); err != nil {
			return err
		}
	case jobs == "p" && executions == "p":
		var head bool
		if err := tx.QueryRowContext(ctx, "SELECT to_regclass('ageui_history_job_head') IS NOT NULL").Scan(&head); err != nil {
			return err
		}
		if !head {
			return errors.New("missing PostgreSQL history job head table")
		}
	case jobs == "r" && executions == "r":
		slog.InfoContext(ctx, "history_unpartitioned", "migration", "backend/migrations/history_partitions.sql")
		return nil
	default:
		return errors.New("inconsistent PostgreSQL history tables")
	}
	a.months = make(map[int64]bool)
	return nil
}

// Only the importer uses this cache. Finish DDL before COPY so the exclusive
// parent table lock is not held while writing a whole batch of jobs.
func (a *historyArchive) ensureMonths(ctx context.Context, records []archivedExecution) error {
	for _, row := range records {
		t := time.Unix(row.job.Ended, 0).UTC()
		start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		if a.months[start.Unix()] {
			continue
		}
		if err := a.createMonth(ctx, start); err != nil {
			return err
		}
		a.months[start.Unix()] = true
	}
	return nil
}

func (a *historyArchive) createMonth(ctx context.Context, start time.Time) error {
	tx, err := workerTx(ctx, a.workerDB())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926042, 1)"); err != nil {
		return err
	}
	for _, parent := range []string{"ageui_history_execution", "ageui_history_job"} {
		child := parent + "_" + start.Format("2006_01")
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_inherits WHERE inhparent=to_regclass($1) AND inhrelid=to_regclass($2))`, parent, child).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		// Identifiers are constants plus a numeric UTC month. PostgreSQL does not
		// accept bind parameters in partition bounds.
		ddl := fmt.Sprintf("CREATE TABLE %s PARTITION OF %s FOR VALUES FROM (%d) TO (%d)", child, parent, start.Unix(), start.AddDate(0, 1, 0).Unix())
		if _, err = tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return tx.Commit()
}
