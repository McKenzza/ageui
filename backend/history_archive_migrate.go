package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// Early archive deployments kept the SQLite index in the metrics file. Copy
// that index once, including its checkpoint and references to existing blocks.
func (a *historyArchive) migrateSQLiteIndex(ctx context.Context, metricsPath string) error {
	legacyPath, err := filepath.Abs(metricsPath)
	if err != nil {
		return err
	}
	legacyInfo, err := os.Stat(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	archiveInfo, err := os.Stat(filepath.Join(a.dir, "history.sqlite"))
	if err != nil {
		return err
	}
	if os.SameFile(legacyInfo, archiveInfo) {
		return errors.New("metrics SQLite file must be separate from the history archive index")
	}

	var cluster string
	err = a.db.QueryRowContext(ctx, `SELECT cluster FROM ageui_history_checkpoint WHERE cluster=$1`, a.cluster).Scan(&cluster)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	conn, err := a.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(legacyPath), RawQuery: "mode=ro"}).String()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE $1 AS old_metrics`, uri); err != nil {
		return fmt.Errorf("attach previous history index: %w", err)
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE old_metrics`)

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM old_metrics.sqlite_master
	  WHERE type='table' AND name='ageui_history_checkpoint')`).Scan(&exists); err != nil || !exists {
		return err
	}
	var archiveID string
	err = tx.QueryRowContext(ctx, `SELECT archive_id FROM old_metrics.ageui_history_checkpoint WHERE cluster=$1`, a.cluster).Scan(&archiveID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	localID, err := os.ReadFile(filepath.Join(a.dir, ".archive-id"))
	if err != nil {
		return fmt.Errorf("read identifier for existing SQLite history index: %w", err)
	}
	if string(localID) != archiveID {
		return errors.New("existing SQLite history index belongs to a different archive directory")
	}

	// Claim the local index before copying the remaining tables. If another
	// startup already migrated it, there is nothing to copy.
	result, err := tx.ExecContext(ctx, `INSERT INTO main.ageui_history_checkpoint
	  SELECT * FROM old_metrics.ageui_history_checkpoint WHERE cluster=$1
	  ON CONFLICT(cluster) DO NOTHING`, a.cluster)
	if err != nil {
		return err
	}
	copied, err := result.RowsAffected()
	if err != nil || copied == 0 {
		return err
	}
	for _, table := range []string{
		"ageui_history_execution", "ageui_history_job", "ageui_history_daily", "ageui_history_active",
	} {
		query := "INSERT INTO main." + table + " SELECT * FROM old_metrics." + table + " WHERE cluster=$1"
		if _, err := tx.ExecContext(ctx, query, a.cluster); err != nil {
			return fmt.Errorf("copy previous history index table %s: %w", table, err)
		}
	}
	return tx.Commit()
}
