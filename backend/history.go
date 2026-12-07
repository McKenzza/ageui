package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	minHistoryBytes     = 4 << 20
	defaultHistoryBytes = 32 << 20
	maxHistoryBytes     = 512 << 20
	historyBlockSize    = 128 << 10
	maxAccountingRecord = 1 << 20
)

var errHistoryCursor = errors.New("history cursor outside the current window")

type historyJob struct {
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

type historyPage struct {
	Jobs           []historyJob `json:"jobs"`
	BlockBytes     int64        `json:"block_bytes"`
	PageCursor     string       `json:"page_cursor"`
	SnapshotCursor string       `json:"snapshot_cursor"`
	NextCursor     string       `json:"next_cursor,omitempty"`
	Truncated      bool         `json:"truncated"`
}

func accountingSeconds(value int64) int64 {
	// UGE installations can write Unix timestamps in milliseconds.
	if value >= 100_000_000_000 {
		return value / 1000
	}
	return value
}

func parseAccountingRecord(line string) (historyJob, string, bool) {
	fields := strings.SplitN(line, ":", 14)
	if len(fields) != 14 || fields[3] == "" || strings.HasPrefix(line, "#") {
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
}

func (snapshot historySnapshot) cursor(before int64) string {
	return fmt.Sprintf("%s.%d.%d.%d.%d", snapshot.generation, snapshot.window, snapshot.first, snapshot.end, before)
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
		return historySnapshot{idx.generation, window, first, idx.indexedEnd, idx.indexedEnd}, nil
	}

	parts := strings.Split(cursor, ".")
	if len(parts) != 5 || parts[0] != idx.generation {
		return historySnapshot{}, errHistoryCursor
	}
	snapshot := historySnapshot{generation: parts[0]}
	for i, field := range []*int64{&snapshot.window, &snapshot.first, &snapshot.end, &snapshot.before} {
		value, err := strconv.ParseInt(parts[i+1], 10, 64)
		if err != nil || value < 0 {
			return historySnapshot{}, errHistoryCursor
		}
		*field = value
	}
	if snapshot.window > snapshot.first || snapshot.first < idx.window ||
		snapshot.first > snapshot.end || snapshot.before < snapshot.window ||
		snapshot.before > snapshot.end || snapshot.end > idx.indexedEnd ||
		firstHistoryOffset(records, max(snapshot.window, idx.window), snapshot.end) != snapshot.first {
		return historySnapshot{}, errHistoryCursor
	}
	return snapshot, nil
}

type historyFilters struct {
	query, queue, node, result string
	from, until                int64
}

func parseHistoryFilters(values url.Values) (historyFilters, error) {
	var filters historyFilters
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

func (filters historyFilters) matches(job historyJob) bool {
	if (filters.from != 0 && job.Ended < filters.from) || (filters.until != 0 && job.Ended >= filters.until) {
		return false
	}
	failed := job.Failed != 0 || job.ExitStatus != 0
	if (filters.result == "error" && !failed) || (filters.result == "success" && failed) {
		return false
	}
	return (filters.query == "" || filters.query == strconv.FormatInt(job.ID, 10) ||
		strings.Contains(strings.ToLower(job.Name), filters.query)) &&
		(filters.queue == "" || strings.Contains(strings.ToLower(job.Queue), filters.queue)) &&
		(filters.node == "" || strings.Contains(strings.ToLower(job.Node), filters.node))
}

func (idx *accountingIndex) page(ctx context.Context, path, owner, cursor string, limit int, byteLimit int64, filters historyFilters, older bool) (historyPage, error) {
	page := historyPage{Jobs: make([]historyJob, 0, limit), BlockBytes: byteLimit}
	err := idx.read(ctx, path, byteLimit, func(file io.ReaderAt) error {
		records := idx.recordsForOwner(owner)
		snapshot, err := idx.historySnapshot(cursor, records)
		if err != nil {
			return err
		}
		if older && snapshot.window > 0 {
			snapshot.window = max(0, snapshot.window-byteLimit)
			if err := idx.extend(ctx, file, snapshot.window); err != nil {
				return err
			}
			records = idx.recordsForOwner(owner)
			snapshot.first = firstHistoryOffset(records, snapshot.window, snapshot.end)
		}
		page.PageCursor = snapshot.cursor(snapshot.before)
		page.Truncated = snapshot.window > 0
		page.SnapshotCursor = snapshot.cursor(snapshot.end)
		upper := sort.Search(len(records), func(i int) bool { return records[i].offset >= snapshot.end })
		seen := make(map[historyJobKey]struct{})
		var last int64
		for i := upper - 1; i >= 0 && records[i].offset >= snapshot.first; i-- {
			if err := ctx.Err(); err != nil {
				return err
			}
			record := records[i]
			if _, exists := seen[record.key]; exists {
				continue
			}
			// Remember records on previous pages as well, so earlier lines
			// for those jobs do not reappear farther back in the snapshot.
			seen[record.key] = struct{}{}
			if record.offset >= snapshot.before {
				continue
			}
			if len(page.Jobs) == limit && filters == (historyFilters{}) {
				page.NextCursor = snapshot.cursor(last)
				break
			}
			line, job, err := readIndexedJob(file, record, owner)
			if err != nil {
				return err
			}
			if !filters.matches(job) {
				continue
			}
			if len(page.Jobs) == limit {
				page.NextCursor = snapshot.cursor(last)
				break
			}
			columns := strings.SplitN(line, ":", 37)
			job.TaskNumber = accountingTask(columns)
			job.RuntimeSeconds = accountingRuntime(columns, job)
			page.Jobs = append(page.Jobs, job)
			last = record.offset
		}
		return nil
	})
	return page, err
}

func (a *application) serveJobHistory(w http.ResponseWriter, r *http.Request, token, owner string) {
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
	if len(cursor) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_history_cursor", "Недопустимый курсор истории.")
		return
	}
	filters, err := parseHistoryFilters(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_history_filters", "Проверьте значения фильтров истории.")
		return
	}
	page, err := a.accounting.page(r.Context(), a.accountingFile, owner, cursor, limit, a.accountingBytes, filters, cursor != "" && query.Get("older") == "1")
	switch {
	case errors.Is(err, errHistoryCursor):
		writeError(w, http.StatusConflict, "history_changed", "История изменилась. Откройте первую страницу.")
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "История заданий временно недоступна.")
	default:
		if _, signedIn := a.sessions.owner(token); !signedIn {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Войдите в систему.")
			return
		}
		writeJSON(w, http.StatusOK, page)
	}
}
