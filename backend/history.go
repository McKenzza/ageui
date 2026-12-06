package main

import (
	"context"
	"errors"
	"io"
	"net/http"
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
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Queue      string `json:"queue"`
	Node       string `json:"node"`
	Submitted  int64  `json:"submission_time"`
	Started    int64  `json:"start_time"`
	Ended      int64  `json:"end_time"`
	Failed     int64  `json:"failed"`
	ExitStatus int64  `json:"exit_status"`
}

type historyPage struct {
	Jobs       []historyJob `json:"jobs"`
	NextCursor string       `json:"next_cursor,omitempty"`
	Truncated  bool         `json:"truncated"`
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

func (key historyJobKey) cursor() string {
	return strconv.FormatInt(key.id, 10) + "." + strconv.FormatInt(key.submitted, 10)
}

func (idx *accountingIndex) page(ctx context.Context, path, owner, cursor string, limit int, byteLimit int64) (historyPage, error) {
	page := historyPage{Jobs: make([]historyJob, 0, limit)}
	err := idx.read(ctx, path, byteLimit, func(file io.ReaderAt) error {
		page.Truncated = idx.window > 0
		seen := make(map[historyJobKey]struct{})
		found := cursor == ""
		var last historyJobKey
		records := idx.recordsForOwner(owner)
		for i := len(records) - 1; i >= 0; i-- {
			record := records[i]
			key := record.key
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			if !found {
				found = key.cursor() == cursor
				continue
			}
			if len(page.Jobs) == limit {
				page.NextCursor = last.cursor()
				break
			}
			_, job, err := readIndexedJob(file, record, owner)
			if err != nil {
				return err
			}
			page.Jobs = append(page.Jobs, job)
			last = key
		}
		if !found {
			return errHistoryCursor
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
	if len(cursor) > 41 {
		writeError(w, http.StatusBadRequest, "invalid_history_cursor", "Недопустимый курсор истории.")
		return
	}
	page, err := a.accounting.page(r.Context(), a.accountingFile, owner, cursor, limit, a.accountingBytes)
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
