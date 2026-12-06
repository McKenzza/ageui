package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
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

// scanAccountingTail visits complete records from newest to oldest and stops when visit returns false.
func scanAccountingTail(ctx context.Context, path string, limit int64, visit func([]byte) bool) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("accounting is not a regular file")
	}
	start := max(0, info.Size()-limit)
	// The preceding byte identifies a record aligned exactly with the window.
	boundary := max(0, start-1)
	block := make([]byte, historyBlockSize)
	record := make([]byte, maxAccountingRecord)
	recordStart := len(record)
	// Ignore everything after the last newline, including a write still in progress.
	complete, oversized := false, false
	for end := info.Size(); end > boundary; {
		if err := ctx.Err(); err != nil {
			return start > 0, err
		}
		offset := max(boundary, end-int64(len(block)))
		data := block[:end-offset]
		if _, err := file.ReadAt(data, offset); err != nil {
			return start > 0, err
		}
		for len(data) > 0 {
			index := bytes.LastIndexByte(data, '\n')
			part := data[index+1:]
			if complete && !oversized {
				if len(part) > recordStart {
					oversized = true
				} else {
					recordStart -= len(part)
					copy(record[recordStart:], part)
				}
			}
			if index < 0 {
				break
			}
			if complete && !oversized && !visit(record[recordStart:]) {
				return start > 0, nil
			}
			complete, oversized = true, false
			recordStart = len(record)
			data = data[:index]
		}
		end = offset
	}
	if start == 0 && complete && !oversized {
		visit(record[recordStart:])
	}
	return start > 0, nil
}

func accountingSeconds(value int64) int64 {
	// UGE installations can write Unix timestamps in milliseconds.
	if value >= 100_000_000_000 {
		return value / 1000
	}
	return value
}

func parseAccountingRecord(line, owner string) (historyJob, bool) {
	fields := strings.SplitN(line, ":", 14)
	if len(fields) != 14 || fields[3] != owner || strings.HasPrefix(line, "#") {
		return historyJob{}, false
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
			return historyJob{}, false
		}
		*field.dest = value
	}
	job.Submitted = accountingSeconds(job.Submitted)
	job.Started = accountingSeconds(job.Started)
	job.Ended = accountingSeconds(job.Ended)
	return job, job.ID > 0 && job.Ended > 0 && job.Ended < 253_402_300_800
}

func readHistoryPage(ctx context.Context, path, owner, cursor string, limit int, byteLimit int64) (historyPage, error) {
	page := historyPage{Jobs: make([]historyJob, 0, limit)}
	type jobKey struct{ id, submitted int64 }
	seen := make(map[jobKey]struct{})
	found := cursor == ""
	var last string
	truncated, err := scanAccountingTail(ctx, path, byteLimit, func(line []byte) bool {
		job, ok := parseAccountingRecord(string(line), owner)
		if !ok {
			return true
		}
		// Job IDs may wrap. The submission time distinguishes reused IDs.
		key := jobKey{job.ID, job.Submitted}
		if _, exists := seen[key]; exists {
			return true
		}
		seen[key] = struct{}{}
		if !found {
			found = strconv.FormatInt(job.ID, 10)+"."+strconv.FormatInt(job.Submitted, 10) == cursor
			return true
		}
		if len(page.Jobs) == limit {
			page.NextCursor = last
			return false
		}
		page.Jobs = append(page.Jobs, job)
		last = strconv.FormatInt(job.ID, 10) + "." + strconv.FormatInt(job.Submitted, 10)
		return true
	})
	if err != nil {
		return historyPage{}, err
	}
	if !found {
		return historyPage{}, errHistoryCursor
	}
	page.Truncated = truncated
	return page, nil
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
	page, err := readHistoryPage(r.Context(), a.accountingFile, owner, cursor, limit, a.accountingBytes)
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
