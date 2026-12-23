package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"ageui/internal/logging"
)

const (
	minHistoryBytes        = 4 << 20
	defaultHistoryBytes    = 32 << 20
	maxHistoryBytes        = 512 << 20
	initialHistoryBytes    = 1 << 30
	maxHistoryCursorLength = 512
	historyBlockSize       = 128 << 10
	maxAccountingRecord    = 1 << 20
)

var (
	errHistoryCursor = errors.New("history cursor outside the current window")
	errHistoryPage   = errors.New("history page outside the current window")
)

type historyJob struct {
	Owner          string   `json:"owner,omitempty"`
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Queue          string   `json:"queue"`
	Node           string   `json:"node"`
	Submitted      int64    `json:"submission_time"`
	Started        int64    `json:"start_time"`
	Ended          int64    `json:"end_time"`
	Failed         int64    `json:"failed"`
	ExitStatus     int64    `json:"exit_status"`
	TaskNumber     *int64   `json:"task_number"`
	RuntimeSeconds *float64 `json:"runtime_seconds"`
}

type historyOutcomes struct {
	Successful int64 `json:"successful"`
	Failed     int64 `json:"failed"`
}

type historyPage struct {
	Timeline         historyTimeline  `json:"timeline,omitempty"`
	Outcomes         *historyOutcomes `json:"outcomes,omitempty"`
	DetailsCursor    string           `json:"details_cursor,omitempty"`
	Jobs             []historyJob     `json:"jobs"`
	BlockBytes       int64            `json:"block_bytes"`
	PageCursor       string           `json:"page_cursor"`
	SnapshotCursor   string           `json:"snapshot_cursor"`
	NextCursor       string           `json:"next_cursor,omitempty"`
	LastCursor       string           `json:"last_cursor,omitempty"`
	PreviousCursor   string           `json:"previous_cursor,omitempty"`
	CursorPagination bool             `json:"cursor_pagination,omitempty"`
	TotalJobs        *int64           `json:"total_jobs,omitempty"`
	TotalPages       int              `json:"total_pages"`
	Truncated        bool             `json:"truncated"`
	Import           *archiveStatus   `json:"archive_import,omitempty"`
}

func accountingSeconds(value int64) int64 {
	// UGE installations can write Unix timestamps in milliseconds.
	if value >= 100_000_000_000 {
		return value / 1000
	}
	return value
}

func parseAccountingRecord(line string) (historyJob, string, bool) {
	return parseAccountingFields(strings.SplitN(line, ":", 14))
}

func parseAccountingFields(fields []string) (historyJob, string, bool) {
	if len(fields) < 14 || fields[3] == "" || strings.HasPrefix(fields[0], "#") {
		return historyJob{}, "", false
	}
	job := historyJob{Name: fields[4], Queue: fields[0], Node: fields[1]}
	for _, field := range []struct {
		index int
		dest  *int64
	}{
		{5, &job.ID}, {8, &job.Submitted}, {9, &job.Started}, {10, &job.Ended},
		{11, &job.Failed}, {12, &job.ExitStatus},
	} {
		value, err := strconv.ParseInt(fields[field.index], 10, 64)
		if err != nil {
			return historyJob{}, "", false
		}
		*field.dest = value
	}
	job.Submitted = accountingSeconds(job.Submitted)
	job.Started = accountingSeconds(job.Started)
	job.Ended = accountingSeconds(job.Ended)
	return job, fields[3], job.ID > 0 && job.Ended > 0 && job.Ended < 253_402_300_800
}

type historySnapshot struct {
	generation                 string
	window, first, end, before int64
	recentStart, cutoff        int64
	expanded, beforeOlder      bool
}

func (snapshot historySnapshot) cursor(before int64, beforeOlder bool) string {
	return fmt.Sprintf("%s.%d.%d.%d.%d.%d.%d.%t.%t", snapshot.generation,
		snapshot.window, snapshot.first, snapshot.end, before, snapshot.recentStart, snapshot.cutoff, snapshot.expanded, beforeOlder)
}

func firstHistoryOffset(records []accountingRecord, window, end int64) int64 {
	i := sort.Search(len(records), func(i int) bool { return records[i].offset >= window })
	if i < len(records) && records[i].offset < end {
		return records[i].offset
	}
	return end
}

func (idx *accountingIndex) historySnapshot(cursor string, records []accountingRecord) (historySnapshot, error) {
	if cursor == "" {
		window := min(idx.indexedEnd, max(idx.window, idx.info.Size()-idx.byteLimit))
		first := firstHistoryOffset(records, window, idx.indexedEnd)
		return historySnapshot{generation: idx.generation, window: window, first: first, end: idx.indexedEnd, before: idx.indexedEnd}, nil
	}

	parts := strings.Split(cursor, ".")
	if len(parts) != 9 || parts[0] != idx.generation {
		return historySnapshot{}, errHistoryCursor
	}
	snapshot := historySnapshot{generation: parts[0]}
	for i, field := range []*int64{&snapshot.window, &snapshot.first, &snapshot.end, &snapshot.before, &snapshot.recentStart, &snapshot.cutoff} {
		value, err := strconv.ParseInt(parts[i+1], 10, 64)
		if err != nil || value < 0 {
			return historySnapshot{}, errHistoryCursor
		}
		*field = value
	}
	var expandedErr, olderErr error
	snapshot.expanded, expandedErr = strconv.ParseBool(parts[7])
	snapshot.beforeOlder, olderErr = strconv.ParseBool(parts[8])
	if expandedErr != nil || olderErr != nil || snapshot.recentStart > snapshot.end ||
		(snapshot.beforeOlder && !snapshot.expanded) || snapshot.window > snapshot.first || snapshot.first < idx.window ||
		snapshot.first > snapshot.end || snapshot.before < snapshot.window ||
		snapshot.before > snapshot.end || snapshot.end > idx.indexedEnd ||
		firstHistoryOffset(records, max(snapshot.window, idx.window), snapshot.end) != snapshot.first {
		return historySnapshot{}, errHistoryCursor
	}
	return snapshot, nil
}

type historyFilters struct {
	timelineZone               *time.Location
	sortBy                     string
	ascending                  bool
	queues, nodes, owners      []string
	cluster                    bool
	owner                      string
	countOnly, summaryOnly     bool
	global                     bool
	search                     string
	exactID                    int64
	query, queue, node, result string
	from, until                int64
}

func parseHistoryFilters(values url.Values) (historyFilters, error) {
	var filters historyFilters
	for _, field := range []struct {
		key string
		dst *[]string
	}{
		{"queue_is", &filters.queues}, {"node_is", &filters.nodes}, {"owner_is", &filters.owners},
	} {
		for _, value := range values[field.key] {
			if value == "" || len(value) > 256 || strings.ContainsRune(value, 0) || len(*field.dst) >= 2048 {
				return filters, fmt.Errorf("invalid history selection")
			}
			if field.key != "owner_is" {
				value = strings.ToLower(value)
			}
			*field.dst = append(*field.dst, value)
		}
	}
	for _, filter := range []struct {
		key string
		dst *string
	}{
		{"q", &filters.query}, {"queue", &filters.queue}, {"node", &filters.node},
	} {
		value := strings.TrimSpace(values.Get(filter.key))
		if len(value) > 256 {
			return filters, fmt.Errorf("history filter is too long")
		}
		*filter.dst = strings.ToLower(value)
	}
	for _, bound := range []struct {
		key string
		dst *int64
	}{
		{"ended_from", &filters.from}, {"ended_before", &filters.until},
	} {
		if values.Has(bound.key) {
			stamp, err := strconv.ParseInt(values.Get(bound.key), 10, 64)
			if err != nil || stamp <= 0 || stamp > 253_402_300_800 {
				return filters, fmt.Errorf("invalid history date")
			}
			*bound.dst = stamp
		}
	}
	filters.result = values.Get("result")
	if (filters.from != 0 && filters.until != 0 && filters.from >= filters.until) ||
		(filters.result != "" && filters.result != "error" && filters.result != "success") {
		return filters, fmt.Errorf("invalid history range or result")
	}
	return filters, nil
}

func (f historyFilters) matchesQueue(queue string) bool {
	queue = strings.ToLower(queue)
	return strings.Contains(queue, f.queue) && (len(f.queues) == 0 || slices.Contains(f.queues, queue))
}

func (filters historyFilters) matches(job historyJob) bool {
	if (filters.from != 0 && job.Ended < filters.from) || (filters.until != 0 && job.Ended >= filters.until) {
		return false
	}
	if filters.exactID != 0 && job.ID != filters.exactID {
		return false
	}
	if filters.search != "" && !strings.Contains(strings.ToLower(job.Name), filters.search) &&
		!strings.Contains(strings.ToLower(job.Node), filters.search) && !strings.Contains(strings.ToLower(job.Queue), filters.search) {
		return false
	}
	failed := job.Failed != 0 || job.ExitStatus != 0
	if (filters.result == "error" && !failed) || (filters.result == "success" && failed) {
		return false
	}
	return (filters.query == "" || strings.Contains(strconv.FormatInt(job.ID, 10), filters.query) ||
		strings.Contains(strings.ToLower(job.Name), filters.query)) &&
		filters.matchesQueue(job.Queue) &&
		(len(filters.nodes) == 0 || slices.Contains(filters.nodes, strings.ToLower(job.Node))) &&
		(filters.node == "" || strings.Contains(strings.ToLower(job.Node), filters.node))
}

func (snapshot historySnapshot) isOlder(record accountingRecord) bool {
	return snapshot.cutoff != 0 && (record.offset < snapshot.recentStart || record.ended < snapshot.cutoff)
}

func (snapshot historySnapshot) alreadyShown(offset int64, older bool) bool {
	if older != snapshot.beforeOlder {
		return snapshot.beforeOlder
	}
	return offset >= snapshot.before
}

func historyMonthStart(now time.Time) int64 {
	now = now.UTC()
	lastDay := time.Date(now.Year(), now.Month(), 0, 0, 0, 0, 0, time.UTC).Day()
	return now.AddDate(0, -1, min(0, lastDay-now.Day())).Unix()
}

func (idx *accountingIndex) listRecords(owner string, cluster bool) []accountingRecord {
	if !cluster {
		return idx.recordsForOwner(owner)
	}
	size := 0
	for name := range idx.owners {
		size += len(idx.recordsForOwner(name))
	}
	records := make([]accountingRecord, 0, size)
	for name := range idx.owners {
		for _, record := range idx.recordsForOwner(name) {
			record.owner = &name
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].offset < records[j].offset })
	return records
}

func (idx *accountingIndex) page(ctx context.Context, path, owner, cursor string, limit int, byteLimit int64, filters historyFilters, older bool, cutoff int64, pageNumber int) (historyPage, error) {
	page := historyPage{Jobs: make([]historyJob, 0, limit), BlockBytes: byteLimit}
	err := idx.readSnapshot(ctx, path, byteLimit, cursor, func(file io.ReaderAt) error {
		var records []accountingRecord
		if cursor != "" || cutoff == 0 {
			records = idx.listRecords(owner, filters.cluster)
		}
		snapshot, err := idx.historySnapshot(cursor, records)
		if err != nil {
			return err
		}
		if cursor == "" && cutoff != 0 {
			floor := min(snapshot.end, max(0, idx.info.Size()-initialHistoryBytes))
			if err := idx.extend(ctx, file, floor); err != nil {
				return err
			}
			records = idx.listRecords(owner, filters.cluster)
			snapshot.window, snapshot.cutoff = snapshot.end, cutoff
			start := sort.Search(len(records), func(i int) bool { return records[i].offset >= floor })
			for _, record := range records[start:] {
				if record.ended >= cutoff {
					snapshot.window = record.offset
					break
				}
			}
			snapshot.first, snapshot.recentStart = snapshot.window, snapshot.window
		}
		if older {
			snapshot.window = max(0, snapshot.window-byteLimit)
			if err := idx.extend(ctx, file, snapshot.window); err != nil {
				return err
			}
			records = idx.listRecords(owner, filters.cluster)
			snapshot.first = firstHistoryOffset(records, snapshot.window, snapshot.end)
			snapshot.expanded = true
		}
		if pageNumber > 0 {
			snapshot.before, snapshot.beforeOlder = snapshot.end, false
		}
		start, startOlder := snapshot.before, snapshot.beforeOlder
		page.Truncated = snapshot.window > 0
		page.SnapshotCursor = snapshot.cursor(snapshot.end, false)
		summaryOnly := filters.countOnly || filters.timelineZone != nil
		if filters.cluster && !summaryOnly {
			// A personal detail request validates the first offset against the caller's records.
			personal := snapshot
			personal.first = firstHistoryOffset(idx.recordsForOwner(owner), snapshot.window, snapshot.end)
			page.DetailsCursor = personal.cursor(snapshot.end, false)
		}
		upper := sort.Search(len(records), func(i int) bool { return records[i].offset >= snapshot.end })
		type ownedKey struct {
			owner *string
			key   historyJobKey
		}
		seen := make(map[ownedKey]struct{})
		hasTextOrResultFilter := len(filters.queues) > 0 || len(filters.nodes) > 0 || filters.search != "" || filters.query != "" || filters.queue != "" || filters.node != "" || filters.result != ""
		if filters.timelineZone != nil {
			page.Timeline = filters.newTimeline()
		}
		var matching, failed int
		var sorted tailSort
		sorting := filters.sortBy != "" && !summaryOnly
		needsSortData := sorting && filters.sortBy != "id" && filters.sortBy != "ended" && filters.sortBy != "owner"
		last, lastOlder := snapshot.before, snapshot.beforeOlder
		// Keep older entries after the initial month, even when accounting
		// contains out-of-order completion times.
		for _, olderGroup := range []bool{false, true} {
			for i := upper - 1; i >= 0 && records[i].offset >= snapshot.first; i-- {
				if err := ctx.Err(); err != nil {
					return err
				}
				record := records[i]
				if filters.exactID != 0 && record.key.id != filters.exactID {
					continue
				}
				isOlder := snapshot.isOlder(record)
				if isOlder != olderGroup {
					continue
				}
				rowOwner := owner
				if filters.cluster {
					rowOwner = *record.owner
					if (len(filters.owners) > 0 && !slices.Contains(filters.owners, rowOwner)) || (filters.owner != "" && !strings.Contains(strings.ToLower(rowOwner), filters.owner)) {
						continue
					}
				}
				key := ownedKey{record.owner, record.key}
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
				if isOlder && !snapshot.expanded {
					page.Truncated = true
					continue
				}
				if (filters.from != 0 && record.ended < filters.from) ||
					(filters.until != 0 && record.ended >= filters.until) {
					continue
				}
				skipForPage := pageNumber > 0 && matching/limit+1 < pageNumber
				before := skipForPage || snapshot.alreadyShown(record.offset, isOlder)
				var line string
				var job historyJob
				needsRow := !summaryOnly && !before && len(page.Jobs) < limit
				if (needsRow && !sorting) || needsSortData || hasTextOrResultFilter {
					line, job, err = readIndexedJob(file, record, rowOwner)
					if err != nil {
						return err
					}
					if !filters.matches(job) {
						continue
					}
				}
				matching++
				if page.Timeline != nil {
					var failures int64
					if record.failed {
						failures = 1
					}
					page.Timeline.add(filters, record.ended, 1, failures)
					continue
				}
				if record.failed {
					failed++
				}
				if filters.countOnly {
					continue
				}
				if sorting {
					sorted.add(i, filters.sortBy, job, line)
					continue
				}
				if skipForPage {
					start, startOlder = record.offset, isOlder
				}
				if before {
					continue
				}
				if !needsRow {
					if page.NextCursor == "" {
						page.NextCursor = snapshot.cursor(last, lastOlder)
						if filters.global {
							return nil
						}
					}
					continue
				}
				columns := strings.SplitN(line, ":", 37)
				if filters.cluster {
					job.Owner = rowOwner
				}
				job.TaskNumber = accountingTask(columns)
				job.RuntimeSeconds = accountingRuntime(columns, job)
				page.Jobs = append(page.Jobs, job)
				last, lastOlder = record.offset, isOlder
			}
			if snapshot.cutoff == 0 {
				break
			}
		}
		if page.Timeline != nil {
			return nil
		}
		if filters.countOnly {
			count := int64(matching)
			page.TotalJobs = &count
			return nil
		}
		page.Outcomes = &historyOutcomes{Successful: int64(matching - failed), Failed: int64(failed)}
		page.TotalPages = max(1, (matching+limit-1)/limit)
		if pageNumber > page.TotalPages {
			return errHistoryPage
		}
		if sorting {
			return sorted.page(ctx, file, records, owner, snapshot, filters, pageNumber, limit, &page)
		}
		page.PageCursor = snapshot.cursor(start, startOlder)
		return nil
	})
	return page, err
}

func logHistoryFailure(ctx context.Context, operation string, err error) {
	reason := "read_failed"
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	case errors.Is(err, os.ErrNotExist):
		reason = "file_missing"
	case errors.Is(err, os.ErrPermission):
		reason = "permission_denied"
	}
	logging.RequestLogger(ctx).WarnContext(ctx, "accounting_read_failed", "operation", operation, "reason", reason)
}

func (a *application) clusterJobScope(w http.ResponseWriter, r *http.Request, owner string, listAll permission) (bool, bool) {
	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != "own" && scope != "all" {
		writeError(w, 400, "invalid_scope", "Неизвестная область просмотра задач.")
		return false, false
	}
	if scope == "all" && !a.sessionAccess(owner).can(listAll) {
		writeError(w, 403, "forbidden", "Общий список задач недоступен.")
		return false, false
	}
	return scope == "all", true
}

func (a *application) serveJobHistory(w http.ResponseWriter, r *http.Request, token, owner string) {
	all, ok := a.clusterJobScope(w, r, owner, historyReadAll)
	if !ok {
		return
	}
	query := r.URL.Query()
	limit := 20
	if query.Has("limit") {
		switch query.Get("limit") {
		case "10":
			limit = 10
		case "20":
		case "50":
			limit = 50
		default:
			writeError(w, http.StatusBadRequest, "invalid_history_limit", "Допустимый размер страницы: 10, 20 или 50.")
			return
		}
	}
	cursor := query.Get("cursor")
	if len(cursor) > maxHistoryCursorLength {
		writeError(w, http.StatusBadRequest, "invalid_history_cursor", "Недопустимый курсор истории.")
		return
	}
	filters, err := parseHistoryFilters(query)
	filters.sortBy = query.Get("sort")
	order := query.Get("order")
	if (filters.sortBy != "" && historySortColumn(filters.sortBy, false) == "") || (order != "" && order != "asc" && order != "desc") {
		writeError(w, 400, "invalid_history_sort", "Проверьте сортировку истории.")
		return
	}
	filters.ascending = order == "asc"
	filters.cluster = all
	if all {
		filters.owner = strings.ToLower(strings.TrimSpace(query.Get("owner")))
	}
	if err != nil || len(filters.owner) > 256 || strings.ContainsRune(filters.owner, 0) {
		writeError(w, http.StatusBadRequest, "invalid_history_filters", "Проверьте значения фильтров истории.")
		return
	}
	if query.Get("options") == "years" {
		zone, err := profileLocation(query.Get("timezone"))
		if err != nil {
			writeError(w, 400, "invalid_timezone", "Проверьте часовой пояс.")
			return
		}
		a.serveHistoryYears(w, r, token, owner, all, zone)
		return
	}
	if query.Get("options") == "1" {
		a.serveHistoryOptions(w, r, token, owner, cursor, filters)
		return
	}
	older := query.Get("older") == "1"
	pageNumber := 0
	if query.Has("page") {
		pageNumber, err = strconv.Atoi(query.Get("page"))
		if err != nil || pageNumber < 1 || older {
			writeError(w, http.StatusBadRequest, "invalid_history_page", "Укажите допустимый номер страницы истории.")
			return
		}
	}
	if query.Get("pagination") == "timeline" {
		filters.timelineZone, err = profileLocation(query.Get("timezone"))
		if err != nil || older || pageNumber > 0 {
			writeError(w, 400, "invalid_history_filters", "Проверьте параметры графика.")
			return
		}
	}
	filters.summaryOnly = query.Get("pagination") == "summary"
	if filters.summaryOnly && (!strings.HasPrefix(cursor, archiveCursorPrefix) || older || pageNumber > 0) {
		writeError(w, 400, "invalid_history_page", "Для итогов укажите снимок индексированной истории.")
		return
	}
	filters.countOnly = query.Get("pagination") == "count"
	if filters.countOnly && (cursor != "" || older || pageNumber > 0) {
		writeError(w, 400, "invalid_history_page", "Для подсчёта задач укажите только фильтры.")
		return
	}
	var page historyPage
	if a.historyArchive.useIndex(cursor) {
		if a.historyArchive == nil {
			err = errHistoryCursor
		} else {
			page, err = a.historyArchive.page(r.Context(), owner, cursor, limit, filters, pageNumber, query.Get("pagination") == "cursor")
		}
	} else {
		page, err = a.accounting.page(r.Context(), a.accountingFile, owner, cursor, limit, a.accountingBytes, filters, cursor != "" && older,
			historyMonthStart(time.Now()), pageNumber)
	}
	a.writeHistoryPage(w, r, token, page, err)
}

func (a *application) writeHistoryPage(w http.ResponseWriter, r *http.Request, token string, page historyPage, err error) {
	if historyTimedOut(w, r) {
		return
	}
	page.Import = a.historyArchive.currentStatus()
	switch {
	case errors.Is(err, errHistoryCursor):
		writeError(w, http.StatusConflict, "history_changed", "История изменилась. Откройте первую страницу.")
	case errors.Is(err, errHistoryPage):
		writeError(w, http.StatusBadRequest, "invalid_history_page", "Укажите допустимый номер страницы истории.")
	case err != nil:
		logHistoryFailure(r.Context(), "list", err)
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "История заданий временно недоступна.")
	default:
		if !a.sessionValid(w, r, token) {
			return
		}
		writeJSON(w, http.StatusOK, page)
	}
}
