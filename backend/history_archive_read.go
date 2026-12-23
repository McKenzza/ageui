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
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const archiveCursorPrefix = "archive:"

func (a *historyArchive) useIndex(cursor string) bool {
	return strings.HasPrefix(cursor, archiveCursorPrefix) ||
		(cursor == "" && a != nil && a.currentStatus().Percent == 100)
}

type archiveSeek struct {
	key     historyJob
	reverse bool
}

type archiveSnapshot struct {
	end      int64
	offset   int
	lastSize int
	seek     *archiveSeek
}

func (a *historyArchive) snapshot(ctx context.Context, cursor string) (archiveSnapshot, error) {
	return a.snapshotOn(ctx, a.db, cursor)
}

func (a *historyArchive) snapshotOn(ctx context.Context, db *sql.DB, cursor string) (archiveSnapshot, error) {
	var current int64
	var ready bool
	err := db.QueryRowContext(ctx, `SELECT committed,ready FROM ageui_history_checkpoint WHERE cluster=$1`,
		a.cluster).Scan(&current, &ready)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !ready) {
		return archiveSnapshot{}, errHistoryCursor
	}
	if err != nil {
		return archiveSnapshot{}, err
	}
	if cursor == "" {
		return archiveSnapshot{end: current}, nil
	}
	parts := strings.Split(strings.TrimPrefix(cursor, archiveCursorPrefix), ":")
	if len(parts) != 2 && len(parts) != 3 && len(parts) != 5 && len(parts) != 6 {
		return archiveSnapshot{}, errHistoryCursor
	}
	end, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || end < 0 || end > current {
		return archiveSnapshot{}, errHistoryCursor
	}
	snapshot := archiveSnapshot{end: end}
	if len(parts) == 2 {
		snapshot.offset, err = strconv.Atoi(parts[1])
		if err != nil || snapshot.offset < 0 {
			return archiveSnapshot{}, errHistoryCursor
		}
		return snapshot, nil
	}
	if len(parts) == 3 {
		snapshot.lastSize, err = strconv.Atoi(parts[2])
		if parts[1] != "last" || err != nil || snapshot.lastSize < 1 || snapshot.lastSize > 50 {
			return archiveSnapshot{}, errHistoryCursor
		}
		return snapshot, nil
	}
	if parts[1] != "next" && parts[1] != "previous" {
		return archiveSnapshot{}, errHistoryCursor
	}
	key := historyJob{}
	for i, field := range []*int64{&key.Ended, &key.ID, &key.Submitted} {
		*field, err = strconv.ParseInt(parts[i+2], 10, 64)
		if err != nil || *field < 0 {
			return archiveSnapshot{}, errHistoryCursor
		}
	}
	if len(parts) == 6 {
		key.Owner = parts[5]
	}
	snapshot.seek = &archiveSeek{key: key, reverse: parts[1] == "previous"}
	return snapshot, nil
}

func archiveCursor(end int64, offset int) string {
	return fmt.Sprintf("%s%d:%d", archiveCursorPrefix, end, offset)
}

func archiveSeekCursor(end int64, direction string, job historyJob) string {
	cursor := fmt.Sprintf("%s%d:%s:%d:%d:%d", archiveCursorPrefix, end, direction, job.Ended, job.ID, job.Submitted)
	if job.Owner != "" {
		cursor += ":" + job.Owner
	}
	return cursor
}

func historyCondition(where string, args []any, condition string, values ...any) (string, []any) {
	params := make([]any, len(values))
	for i, value := range values {
		args = append(args, value)
		params[i] = fmt.Sprintf("$%d", len(args))
	}
	return where + fmt.Sprintf(condition, params...), args
}

func applyHistoryFilters(where string, args []any, filters historyFilters) (string, []any) {
	contains := func(s string) string {
		return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s) + "%"
	}
	addSelection := func(column string, values []string) {
		if len(values) == 0 {
			return
		}
		params := make([]string, len(values))
		for i, value := range values {
			args = append(args, value)
			params[i] = "$" + strconv.Itoa(len(args))
		}
		where += " AND " + column + " IN (" + strings.Join(params, ",") + ")"
	}
	addSelection("queue_search", filters.queues)
	addSelection("node_search", filters.nodes)
	if filters.cluster {
		addSelection("owner_name", filters.owners)
	}
	if filters.cluster && filters.owner != "" {
		where, args = historyCondition(where, args, ` AND LOWER(owner_name) LIKE %s ESCAPE '!'`, contains(filters.owner))
	}
	if filters.exactID != 0 {
		where, args = historyCondition(where, args, " AND job_id=%s", filters.exactID)
	}
	if filters.search != "" {
		pattern := contains(filters.search)
		where, args = historyCondition(where, args, ` AND (name_search LIKE %s ESCAPE '!' OR queue_search LIKE %s ESCAPE '!' OR node_search LIKE %s ESCAPE '!')`, pattern, pattern, pattern)
	}
	if filters.query != "" {
		pattern := contains(filters.query)
		// Job IDs are positive integers. A non-digit term can only match
		// the name, so PostgreSQL can use the name index alone.
		if strings.Trim(filters.query, "0123456789") == "" {
			where, args = historyCondition(where, args, ` AND (CAST(job_id AS TEXT) LIKE %s ESCAPE '!' OR name_search LIKE %s ESCAPE '!')`, pattern, pattern)
		} else {
			where, args = historyCondition(where, args, ` AND name_search LIKE %s ESCAPE '!'`, pattern)
		}
	}
	if filters.queue != "" {
		where, args = historyCondition(where, args, ` AND queue_search LIKE %s ESCAPE '!'`, contains(filters.queue))
	}
	if filters.node != "" {
		where, args = historyCondition(where, args, ` AND node_search LIKE %s ESCAPE '!'`, contains(filters.node))
	}
	if filters.from != 0 {
		where, args = historyCondition(where, args, ` AND ended>=%s`, filters.from)
	}
	if filters.until != 0 {
		where, args = historyCondition(where, args, ` AND ended<%s`, filters.until)
	}
	// Keep the partial index predicate visible even in generic plans.
	switch filters.result {
	case "error":
		where += " AND failed"
	case "success":
		where += " AND NOT failed"
	}
	return where, args
}

func (a *historyArchive) page(ctx context.Context, owner, cursor string, limit int, filters historyFilters,
	pageNumber int, cursorPagination bool) (pageResult historyPage, opErr error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_page", time.Now(), &opErr)
	}
	db := a.db
	if filters.timelineZone != nil || !cursorPagination {
		db = a.statsDB()
	}
	snapshot, err := a.snapshotOn(ctx, db, cursor)
	if err != nil {
		return historyPage{}, err
	}
	if filters.summaryOnly && (snapshot.seek != nil || snapshot.lastSize != 0 || snapshot.offset != 0) {
		return historyPage{}, errHistoryCursor
	}
	end, offset := snapshot.end, snapshot.offset
	if pageNumber > 0 {
		if pageNumber-1 > math.MaxInt/limit {
			return historyPage{}, errHistoryPage
		}
		offset = (pageNumber - 1) * limit
		snapshot.seek = nil
		snapshot.lastSize = 0
	}
	if snapshot.lastSize > limit {
		return historyPage{}, errHistoryCursor
	}
	cursorPagination = cursorPagination || snapshot.seek != nil || snapshot.lastSize > 0
	where := ` FROM ageui_history_job WHERE cluster=$1 AND version_at<=$2
	  AND (valid_until IS NULL OR valid_until>$2)`
	args := []any{a.cluster, end}
	if !filters.cluster {
		where, args = historyCondition(where, args, " AND owner_name=%s", owner)
	}
	where, args = applyHistoryFilters(where, args, filters)
	result := historyPage{Jobs: []historyJob{}, BlockBytes: defaultHistoryBytes,
		SnapshotCursor: archiveCursor(end, 0), PageCursor: archiveCursor(end, offset), CursorPagination: cursorPagination}
	if filters.timelineZone != nil {
		key := cacheKey("timeline", where, args, filters.timelineZone.String())
		result.Timeline, err = cachedStats(ctx, a, key, 5*time.Minute, func(work context.Context, db historyReader) (historyTimeline, error) {
			_, points, ok, err := a.rollupJobs(work, db, owner, end, filters)
			if ok || err != nil {
				return points, err
			}
			return a.timeline(work, db, filters, where, args)
		})
		return result, err
	}
	if !cursorPagination {
		summary, err := a.summary(ctx, where, args, owner, end, filters)
		if err != nil {
			return historyPage{}, err
		}
		count, failed := summary.Total, summary.Failed
		if filters.countOnly || filters.summaryOnly {
			result.TotalJobs = &count
			if filters.countOnly {
				return result, nil
			}
		}
		result.Outcomes = &historyOutcomes{Successful: count - failed, Failed: failed}
		result.TotalPages = int(max(1, (count+int64(limit)-1)/int64(limit)))
		if result.TotalPages > 1 {
			lastSize := (count-1)%int64(limit) + 1
			result.LastCursor = fmt.Sprintf("%s%d:last:%d", archiveCursorPrefix, end, lastSize)
		}
		if filters.summaryOnly {
			return result, nil
		}
		if pageNumber > result.TotalPages {
			return historyPage{}, errHistoryPage
		}
	}

	var order string
	reverse := false
	if filters.exactID != 0 && !filters.cluster {
		// The global search endpoint paginates repeated IDs by submission time.
		order = " ORDER BY submitted DESC"
		if seek := snapshot.seek; seek != nil {
			where, args = historyCondition(where, args, " AND submitted<%s", seek.key.Submitted)
		}
	} else {
		where, args, order, reverse, err = a.sortedPage(owner, filters, snapshot, where, args)
		if err != nil {
			return historyPage{}, err
		}
		if snapshot.seek != nil || snapshot.lastSize > 0 {
			result.PageCursor = cursor
		}
		if snapshot.lastSize > 0 {
			limit = snapshot.lastSize
		}
	}
	query := "SELECT payload,owner_name" + where + order + fmt.Sprintf(" LIMIT $%d", len(args)+1)
	args = append(args, limit+1)
	if offset != 0 {
		query += fmt.Sprintf(" OFFSET $%d", len(args)+1)
		args = append(args, offset)
	}
	// The snapshot predicate, sort and cursor must stay identical on retry.
	read := func(work context.Context, source historyReader) ([]historyJob, error) {
		return readHistoryPage(work, source, query, args, filters.cluster)
	}
	if filters.global {
		result.Jobs, err = read(ctx, db)
	} else {
		result.Jobs, err = runHistoryRead(ctx, a, db, a.pools.pageReplica, read)
	}
	if err != nil {
		return historyPage{}, err
	}
	if len(result.Jobs) == 0 {
		if pageNumber > 1 {
			return historyPage{}, errHistoryPage
		}
		return result, nil
	}
	more := len(result.Jobs) > limit
	if more {
		result.Jobs = result.Jobs[:limit]
	}
	if !cursorPagination {
		if more {
			result.NextCursor = archiveCursor(end, offset+limit)
		}
		return result, nil
	}

	hasPrevious, hasNext := offset > 0 || snapshot.seek != nil, more
	if reverse {
		slices.Reverse(result.Jobs)
		hasPrevious, hasNext = more, snapshot.lastSize == 0
	}
	if hasPrevious {
		result.PreviousCursor = archiveSeekCursor(end, "previous", result.Jobs[0])
	}
	if hasNext {
		result.NextCursor = archiveSeekCursor(end, "next", result.Jobs[len(result.Jobs)-1])
	}
	return result, nil
}

// Accumulate each attempt separately so a mid-stream failure cannot leak
// rows into the next attempt or change the page boundaries.
func readHistoryPage(ctx context.Context, db historyReader, query string, args []any, cluster bool) ([]historyJob, error) {
	jobs := []historyJob{}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var payload string
		var job historyJob
		var rowOwner string
		if err := rows.Scan(&payload, &rowOwner); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(payload), &job); err != nil {
			return nil, err
		}
		if cluster {
			job.Owner = rowOwner
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return jobs, nil
}

const archiveRecordBatchSize = 128

type archiveRecordRef struct {
	raw             []byte
	block           string
	offset, length  int64
	ended, position int64
}

func (a *historyArchive) recordColumn() string {
	if a.postgres {
		return "raw_record"
	}
	return "block_path"
}

func (ref *archiveRecordRef) recordTarget(postgres bool) any {
	if postgres {
		return &ref.raw
	}
	return &ref.block
}

func (a *historyArchive) recordRefs(ctx context.Context, owner string, key historyJobKey, end int64,
	limit int, before *archiveRecordRef) (references []archiveRecordRef, opErr error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_details", time.Now(), &opErr)
	}
	query := `SELECT ` + a.recordColumn() + `,record_offset,record_length,ended,position FROM ageui_history_execution
	  WHERE cluster=$1 AND owner_name=$2 AND job_id=$3 AND submitted=$4 AND position<$5`
	if a.months != nil {
		// The head spans all attempts, including late arrivals. The position
		// predicate still enforces the requested historical snapshot.
		const head = " FROM ageui_history_job_head WHERE cluster=$1 AND owner_name=$2 AND job_id=$3 AND submitted=$4)"
		query += " AND ended BETWEEN (SELECT first_ended" + head + " AND (SELECT ended" + head
	}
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
		if err := rows.Scan(ref.recordTarget(a.postgres), &ref.offset, &ref.length, &ref.ended, &ref.position); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (a *historyArchive) visitRecords(ctx context.Context, owner string, key historyJobKey, cursor string, all bool,
	visit func(string, historyJob)) error {
	snapshot, err := a.snapshot(ctx, cursor)
	if err != nil {
		return err
	}
	return a.visitSnapshot(ctx, owner, key, snapshot, all, visit)
}

func (a *historyArchive) visitSnapshot(ctx context.Context, owner string, key historyJobKey, snapshot archiveSnapshot, all bool, visit func(string, historyJob)) error {
	limit := 1
	if all {
		limit = archiveRecordBatchSize
		if a.postgres {
			// A batch contains full records (up to 1 MiB each), not just offsets.
			limit = 16
		}
	}

	// Close each query before decompressing its blocks so a large card does
	// not hold a database connection while reading and parsing the archive.
	blocks := make(map[string][]byte)
	var before *archiveRecordRef
	for {
		refs, err := a.recordRefs(ctx, owner, key, snapshot.end, limit, before)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, ok := blocks[ref.block]
			if a.postgres {
				data = ref.raw
			} else if !all {
				data, err = a.readBlock(ref.block, &ref)
				if err != nil {
					return err
				}
				ref.offset = 0
			} else if !ok {
				data, err = a.readBlock(ref.block, nil)
				if err != nil {
					return err
				}
				if len(blocks) == 4 {
					clear(blocks)
				}
				blocks[ref.block] = data
			}
			line, job, err := ref.decode(data, owner, key)
			if err != nil {
				return err
			}
			visit(line, job)
		}
		if !all || len(refs) < limit {
			return nil
		}
		last := refs[len(refs)-1]
		before = &archiveRecordRef{ended: last.ended, position: last.position}
	}
}

func (ref archiveRecordRef) decode(data []byte, owner string, key historyJobKey) (string, historyJob, error) {
	if ref.offset < 0 || ref.length <= 0 || ref.offset > int64(len(data)) || ref.length >= int64(len(data))-ref.offset ||
		data[ref.offset+ref.length] != '\n' {
		return "", historyJob{}, errors.New("invalid execution reference in history archive")
	}
	line := string(data[ref.offset : ref.offset+ref.length])
	job, recordOwner, ok := parseAccountingRecord(line)
	if !ok || recordOwner != owner || job.key() != key {
		return "", historyJob{}, errors.New("history archive execution does not match the requested job")
	}
	return line, job, nil
}

func (a *historyArchive) readBlock(path string, single *archiveRecordRef) ([]byte, error) {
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
	reader := &io.LimitedReader{R: gz, N: maxBlock + 1}
	var data []byte
	if single == nil {
		data, err = io.ReadAll(reader)
	} else {
		// Keep just the requested line and its newline. Drain the rest so gzip
		// still validates the checksum and the block size limit still applies.
		if single.offset < 0 || single.length <= 0 || single.length > maxAccountingRecord || single.offset >= maxBlock-single.length {
			return nil, errors.New("invalid execution reference in history archive")
		}
		if _, err = io.CopyN(io.Discard, reader, single.offset); err != nil {
			return nil, err
		}
		data = make([]byte, single.length+1)
		if _, err = io.ReadFull(reader, data); err == nil {
			_, err = io.Copy(io.Discard, reader)
		}
	}
	if err == nil && reader.N == 0 {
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

func (a *historyArchive) report(ctx context.Context, owner string, from, until int64) (reportRows []historyReportRow, opErr error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_report", time.Now(), &opErr)
	}
	return runHistoryReport(ctx, a, func(tx *sql.Tx) ([]historyReportRow, error) {
		rows, err := tx.QueryContext(ctx, `SELECT queue_name,SUM(executions),SUM(runtime_seconds),SUM(cpu_seconds)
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
	})
}

func (a *historyArchive) saveActive(ctx context.Context, jobs map[string][]job, observed time.Time) (opErr error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_active", time.Now(), &opErr)
	}
	tx, err := workerTx(ctx, a.workerDB())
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

// A local day can begin after 00:00 or contain two midnights. Find the
// earliest instant of the requested civil date, including skipped dates.
func reportBoundary(day string, loc *time.Location) (time.Time, error) {
	date, err := time.Parse(time.DateOnly, day)
	if err != nil || loc == time.UTC {
		return date, err
	}
	lo, hi := date.Unix()-86400, date.Unix()+86400
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if time.Unix(mid, 0).In(loc).Format(time.DateOnly) < day {
			lo = mid
		} else {
			hi = mid
		}
	}
	return time.Unix(hi, 0).In(loc), nil
}

func (a *application) serveHistoryReport(w http.ResponseWriter, r *http.Request, owner string) {
	if a.historyArchive == nil {
		writeError(w, http.StatusNotFound, "history_archive_disabled", "Архив истории отключён.")
		return
	}
	query := r.URL.Query()
	loc, zoneErr := profileLocation(query.Get("timezone"))
	if zoneErr != nil || (query.Get("group") == "" && loc != time.UTC) {
		writeError(w, 400, "invalid_timezone", "Укажите часовой пояс для сгруппированного отчёта.")
		return
	}
	from, fromErr := reportBoundary(query.Get("from"), loc)
	until, untilErr := reportBoundary(query.Get("until"), loc)
	if fromErr != nil || untilErr != nil || !from.Before(until) {
		writeError(w, http.StatusBadRequest, "invalid_history_report_period", "Укажите начало и конец периода.")
		return
	}
	if a.historyArchive.currentStatus().Percent != 100 {
		writeError(w, http.StatusServiceUnavailable, "history_archive_importing", "Первичный импорт истории ещё не завершён.")
		return
	}
	var filters historyFilters
	var parseErr error
	if query.Has("analytics") && (query.Get("analytics") != "1" || query.Get("group") == "") {
		writeError(w, http.StatusBadRequest, "invalid_history_filters", "Некорректные фильтры отчёта.")
		return
	}
	switch query.Get("group") {
	case "":
	case "month", "week", "day":
		filters, parseErr = parseHistoryFilters(query)
		if parseErr != nil || query.Has("ended_from") || query.Has("ended_before") {
			writeError(w, http.StatusBadRequest, "invalid_history_filters", "Некорректные фильтры отчёта.")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "invalid_history_group", "Некорректная группировка отчёта.")
		return
	}
	filters.from, filters.until = from.Unix(), until.Unix()
	rows, err := a.historyArchive.cachedReport(r.Context(), owner, query.Get("group"), filters, query.Has("analytics"), loc)
	if historyTimedOut(w, r) {
		return
	}
	if errors.Is(err, errAnalysisTooLarge) {
		writeError(w, http.StatusUnprocessableEntity, "history_analysis_too_large", "Сократите период расширенного отчёта.")
		return
	}
	if err != nil {
		logHistoryFailure(r.Context(), "report", err)
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "Отчёт по заданиям временно недоступен.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(rows)
}
