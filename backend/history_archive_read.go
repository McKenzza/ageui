package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const archiveCursorPrefix = "archive:"

func (a *historyArchive) useIndex(cursor string) bool {
	return strings.HasPrefix(cursor, archiveCursorPrefix) ||
		(cursor == "" && a != nil && a.currentStatus().Percent == 100)
}

func (a *historyArchive) snapshot(ctx context.Context, cursor string) (int64, int, error) {
	var current int64
	var ready bool
	err := a.db.QueryRowContext(ctx, `SELECT committed,ready FROM ageui_history_checkpoint WHERE cluster=$1`,
		a.cluster).Scan(&current, &ready)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !ready) {
		return 0, 0, errHistoryCursor
	}
	if err != nil {
		return 0, 0, err
	}
	if cursor == "" {
		return current, 0, nil
	}
	stamp, page, ok := strings.Cut(strings.TrimPrefix(cursor, archiveCursorPrefix), ":")
	end, endErr := strconv.ParseInt(stamp, 10, 64)
	offset, offsetErr := strconv.Atoi(page)
	if !ok || endErr != nil || offsetErr != nil || end < 0 || end > current || offset < 0 {
		return 0, 0, errHistoryCursor
	}
	return end, offset, nil
}

func archiveCursor(end int64, offset int) string {
	return fmt.Sprintf("%s%d:%d", archiveCursorPrefix, end, offset)
}

func (a *historyArchive) page(ctx context.Context, owner, cursor string, limit int, filters historyFilters, pageNumber int) (historyPage, error) {
	end, offset, err := a.snapshot(ctx, cursor)
	if err != nil {
		return historyPage{}, err
	}
	where := ` FROM ageui_history_job WHERE cluster=$1 AND owner_name=$2 AND version_at<=$3
	  AND (valid_until IS NULL OR valid_until>$3)`
	args := []any{a.cluster, owner, end}
	add := func(condition string, values ...any) {
		params := make([]any, len(values))
		for i, value := range values {
			args = append(args, value)
			params[i] = fmt.Sprintf("$%d", len(args))
		}
		where += fmt.Sprintf(condition, params...)
	}
	contains := func(s string) string {
		return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s) + "%"
	}
	if filters.query != "" {
		pattern := contains(filters.query)
		add(` AND (CAST(job_id AS TEXT) LIKE %s ESCAPE '!' OR name_search LIKE %s ESCAPE '!')`, pattern, pattern)
	}
	if filters.queue != "" {
		add(` AND queue_search LIKE %s ESCAPE '!'`, contains(filters.queue))
	}
	if filters.node != "" {
		add(` AND node_search LIKE %s ESCAPE '!'`, contains(filters.node))
	}
	if filters.from != 0 {
		add(` AND ended>=%s`, filters.from)
	}
	if filters.until != 0 {
		add(` AND ended<%s`, filters.until)
	}
	if filters.result != "" {
		add(` AND failed=%s`, filters.result == "error")
	}
	var count int64
	if err := a.db.QueryRowContext(ctx, "SELECT COUNT(*)"+where, args...).Scan(&count); err != nil {
		return historyPage{}, err
	}
	pages := int(max(1, (count+int64(limit)-1)/int64(limit)))
	if pageNumber > pages {
		return historyPage{}, errHistoryPage
	}
	if pageNumber > 0 {
		offset = (pageNumber - 1) * limit
	}
	result := historyPage{Jobs: []historyJob{}, TotalPages: pages, BlockBytes: defaultHistoryBytes,
		SnapshotCursor: archiveCursor(end, 0), PageCursor: archiveCursor(end, offset)}
	query := "SELECT payload" + where + fmt.Sprintf(" ORDER BY ended DESC,job_id DESC,submitted DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	rows, err := a.db.QueryContext(ctx, query, append(args, limit, offset)...)
	if err != nil {
		return historyPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var payload string
		var job historyJob
		if err := rows.Scan(&payload); err != nil {
			return historyPage{}, err
		}
		if err := json.Unmarshal([]byte(payload), &job); err != nil {
			return historyPage{}, err
		}
		result.Jobs = append(result.Jobs, job)
	}
	if len(result.Jobs) > 0 && int64(offset)+int64(len(result.Jobs)) < count {
		result.NextCursor = archiveCursor(end, offset+len(result.Jobs))
	}
	return result, rows.Err()
}

const archiveRecordBatchSize = 128

type archiveRecordRef struct {
	block           string
	offset, length  int64
	ended, position int64
}

func (a *historyArchive) recordRefs(ctx context.Context, owner string, key historyJobKey, end int64,
	limit int, before *archiveRecordRef) ([]archiveRecordRef, error) {
	query := `SELECT block_path,record_offset,record_length,ended,position FROM ageui_history_execution
	  WHERE cluster=$1 AND owner_name=$2 AND job_id=$3 AND submitted=$4 AND position<$5`
	args := []any{a.cluster, owner, key.id, key.submitted, end, limit}
	if before != nil {
		query += " AND (ended,position)<($7,$8)"
		args = append(args, before.ended, before.position)
	}
	query += " ORDER BY ended DESC,position DESC LIMIT $6"
	rows, err := a.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []archiveRecordRef
	for rows.Next() {
		var ref archiveRecordRef
		if err := rows.Scan(&ref.block, &ref.offset, &ref.length, &ref.ended, &ref.position); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (a *historyArchive) visitRecords(ctx context.Context, owner string, key historyJobKey, cursor string, all bool,
	visit func(string, historyJob)) error {
	end, _, err := a.snapshot(ctx, cursor)
	if err != nil {
		return err
	}
	limit := 1
	if all {
		limit = archiveRecordBatchSize
	}

	// Close each query before decompressing its blocks so a large card does
	// not hold a database connection while reading and parsing the archive.
	blocks := make(map[string][]byte)
	var before *archiveRecordRef
	for {
		refs, err := a.recordRefs(ctx, owner, key, end, limit, before)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, ok := blocks[ref.block]
			if !ok {
				data, err = a.readBlock(ref.block)
				if err != nil {
					return err
				}
				if len(blocks) == 4 {
					clear(blocks)
				}
				blocks[ref.block] = data
			}
			if ref.offset < 0 || ref.length <= 0 || ref.offset > int64(len(data)) || ref.length >= int64(len(data))-ref.offset ||
				data[ref.offset+ref.length] != '\n' {
				return errors.New("invalid execution reference in history archive")
			}
			line := string(data[ref.offset : ref.offset+ref.length])
			job, recordOwner, ok := parseAccountingRecord(line)
			if !ok || recordOwner != owner || job.key() != key {
				return errors.New("history archive execution does not match the requested job")
			}
			visit(line, job)
		}
		if !all || len(refs) < limit {
			return nil
		}
		before = &refs[len(refs)-1]
	}
}

func (a *historyArchive) readBlock(path string) ([]byte, error) {
	if !filepath.IsLocal(path) || filepath.Ext(path) != ".gz" {
		return nil, errors.New("invalid history archive path")
	}
	file, err := os.Open(filepath.Join(a.dir, path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	gz, err := gzip.NewReader(bufio.NewReader(file))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	const maxBlock = archiveBatchBytes + maxAccountingRecord + 1
	data, err := io.ReadAll(io.LimitReader(gz, maxBlock+1))
	if err == nil && len(data) > maxBlock {
		err = errors.New("history archive block exceeds the size limit")
	}
	return data, err
}

type historyReportRow struct {
	Queue          string   `json:"queue"`
	Executions     int64    `json:"executions"`
	RuntimeSeconds *float64 `json:"runtime_seconds"`
	CPUSeconds     *float64 `json:"cpu_seconds"`
}

func (a *historyArchive) report(ctx context.Context, owner string, from, until int64) ([]historyReportRow, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT queue_name,SUM(executions),SUM(runtime_seconds),SUM(cpu_seconds)
	  FROM ageui_history_daily WHERE cluster=$1 AND owner_name=$2 AND day_start>=$3 AND day_start<$4
	  GROUP BY queue_name ORDER BY queue_name`, a.cluster, owner, from, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []historyReportRow{}
	for rows.Next() {
		var row historyReportRow
		if err := rows.Scan(&row.Queue, &row.Executions, &row.RuntimeSeconds, &row.CPUSeconds); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (a *historyArchive) saveActive(ctx context.Context, jobs map[string][]job, observed time.Time) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ageui_history_active WHERE cluster=$1`, a.cluster); err != nil {
		return err
	}
	for owner, entries := range jobs {
		data, err := json.Marshal(entries)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ageui_history_active(cluster,owner_name,payload,observed)
		  VALUES ($1,$2,$3,$4)`, a.cluster, owner, string(data), observed.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *historyArchive) maintainActive(ctx context.Context, cache *jobCache) {
	ticker := time.NewTicker(jobsRefreshInterval)
	defer ticker.Stop()
	var saved time.Time
	for {
		cache.mu.RLock()
		jobs, observed, stale := cache.byOwner, cache.updatedAt, cache.stale
		cache.mu.RUnlock()
		// The cache replaces published snapshots rather than mutating them.
		if !stale && observed.After(saved) {
			if err := a.saveActive(ctx, jobs, observed); err == nil {
				saved = observed
			} else if ctx.Err() == nil {
				slog.WarnContext(ctx, "history_active_snapshot_failed", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) serveHistoryReport(w http.ResponseWriter, r *http.Request, owner string) {
	if a.historyArchive == nil {
		writeError(w, http.StatusNotFound, "history_archive_disabled", "Архив истории отключён.")
		return
	}
	query := r.URL.Query()
	from, fromErr := time.Parse(time.DateOnly, query.Get("from"))
	until, untilErr := time.Parse(time.DateOnly, query.Get("until"))
	if fromErr != nil || untilErr != nil || !from.Before(until) {
		writeError(w, http.StatusBadRequest, "invalid_history_report_period", "Укажите начало и конец периода в UTC.")
		return
	}
	if a.historyArchive.currentStatus().Percent != 100 {
		writeError(w, http.StatusServiceUnavailable, "history_archive_importing", "Первичный импорт истории ещё не завершён.")
		return
	}
	rows, err := a.historyArchive.report(r.Context(), owner, from.Unix(), until.Unix())
	if err != nil {
		logHistoryFailure(r.Context(), "report", err)
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "Отчёт по заданиям временно недоступен.")
		return
	}
	writeJSON(w, http.StatusOK, rows)
}
