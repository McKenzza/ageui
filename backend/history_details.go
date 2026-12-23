package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type historyDetails struct {
	Fields  []jobDetailField   `json:"fields"`
	Records []historyExecution `json:"records"`
}

type historyExecution struct {
	Accounting     []jobDetailField `json:"accounting,omitempty"`
	Node           string           `json:"node"`
	Queue          string           `json:"queue"`
	CPUSeconds     *float64         `json:"cpu_seconds"`
	TaskNumber     *int64           `json:"task_number"`
	RecordNumber   int              `json:"record_number"`
	Started        int64            `json:"start_time"`
	Ended          int64            `json:"end_time"`
	RuntimeSeconds *float64         `json:"runtime_seconds"`
	Failed         int64            `json:"failed"`
	ExitStatus     int64            `json:"exit_status"`
}

func accountingTask(columns []string) *int64 {
	if len(columns) > 35 {
		if number, err := strconv.ParseInt(strings.TrimSpace(columns[35]), 10, 64); err == nil && number >= 0 {
			return &number
		}
	}
	return nil
}

func executionTaskKey(task *int64) int64 {
	if task == nil {
		return -1
	}
	return *task
}

func accountingRuntime(columns []string, job historyJob) *float64 {
	if len(columns) > 13 {
		if seconds, err := strconv.ParseFloat(strings.TrimSpace(columns[13]), 64); err == nil &&
			seconds >= 0 && !math.IsInf(seconds, 0) {
			return &seconds
		}
	}
	if job.Started > 0 && job.Started <= job.Ended {
		seconds := float64(job.Ended - job.Started)
		return &seconds
	}
	return nil
}

func historyDetailFields(record, owner string, job historyJob) []jobDetailField {
	fields := []jobDetailField{
		{Name: "owner", Value: owner},
		{Name: "end_time", Value: time.Unix(job.Ended, 0).UTC().Format(time.RFC3339)},
		{Name: "exit_status", Value: strconv.FormatInt(job.ExitStatus, 10)},
		{Name: "failed", Value: strconv.FormatInt(job.Failed, 10)},
	}
	for _, stamp := range []struct {
		name  string
		value int64
	}{
		{"submission_time", job.Submitted}, {"start_time", job.Started},
	} {
		if stamp.value > 0 && stamp.value < 253_402_300_800 {
			fields = append(fields, jobDetailField{Name: stamp.name, Value: time.Unix(stamp.value, 0).UTC().Format(time.RFC3339)})
		}
	}

	columns := strings.SplitN(record, ":", 40)
	for _, column := range []struct {
		index int
		name  string
	}{
		{2, "group"}, {6, "account"}, {7, "priority"}, {13, "ru_wallclock"},
		{14, "ru_utime"}, {15, "ru_stime"}, {16, "ru_maxrss"}, {25, "ru_inblock"}, {26, "ru_oublock"}, {31, "project"},
		{32, "department"}, {33, "granted_pe"}, {34, "slots"}, {35, "task_number"},
		{36, "cpu"}, {37, "mem"}, {38, "io"},
	} {
		if column.index < len(columns) {
			value := strings.TrimSpace(columns[column.index])
			if value != "" && value != "NONE" {
				fields = append(fields, jobDetailField{Name: column.name, Value: value})
			}
		}
	}
	// Older accounting formats end before some of these columns.
	extended := extendedAccountingFields(record)
	if len(extended) > 39 {
		fields = appendAccountingCategory(fields, extendedAccountingValue(extended, 39))
	}
	if len(extended) > 43 {
		value := strings.TrimSpace(extended[43])
		if id, err := strconv.ParseUint(value, 10, 64); err == nil && id > 0 {
			fields = append(fields, jobDetailField{Name: "arid", Value: value})
		}
	}
	// Altair Grid Engine appends submission metadata after the binding fields.
	for _, column := range []struct {
		index int
		name  string
	}{
		{40, "iow"}, {42, "maxvmem"}, {49, "submit_host"}, {50, "cwd"}, {51, "submit_cmd"},
	} {
		value := extendedAccountingValue(extended, column.index)
		if value != "" {
			fields = append(fields, jobDetailField{Name: column.name, Value: value})
		}
	}
	if binding := extendedAccountingValue(extended, 54); binding != "" && len(extended) > 51 && extended[51] != "" {
		fields = append(fields, jobDetailField{Name: "binding", Value: binding})
	}
	return fields
}

func extendedAccountingFields(record string) []string {
	return strings.SplitN(record, ":", 56)
}

func extendedAccountingValue(fields []string, index int) string {
	if index >= len(fields) {
		return ""
	}
	value := strings.TrimSpace(fields[index])
	if value == "NONE" {
		return ""
	}
	if index == 39 || index == 50 || index == 51 {
		value = strings.ReplaceAll(value, "\xff", ":")
	}
	return value
}

func appendAccountingCategory(fields []jobDetailField, category string) []jobDetailField {
	options := strings.Fields(category)
	for i, option := range options {
		if i+1 >= len(options) || strings.HasPrefix(options[i+1], "-") {
			continue
		}
		switch option {
		case "-l":
			for _, pair := range strings.Split(options[i+1], ",") {
				name, value, ok := strings.Cut(pair, "=")
				if ok && (name == "ram" || name == "h_vmem") && value != "" {
					fields = append(fields, jobDetailField{Name: "requested_" + name, Value: value})
				}
			}
		case "-binding":
			end := i + 1
			for end < len(options) && !strings.HasPrefix(options[end], "-") {
				end++
			}
			fields = append(fields, jobDetailField{Name: "requested_binding", Value: strings.Join(options[i+1:end], " ")})
		case "-pe":
			if i+2 < len(options) && !strings.HasPrefix(options[i+2], "-") {
				fields = append(fields, jobDetailField{Name: "parallel environment", Value: options[i+1] + " range: " + options[i+2]})
			}
		case "-ckpt":
			fields = append(fields, jobDetailField{Name: "checkpoint_name", Value: options[i+1]})
		}
	}
	return fields
}

func (a *application) serveJobHistoryDetails(w http.ResponseWriter, r *http.Request, token, owner, rawID string) {
	id, idErr := strconv.ParseInt(rawID, 10, 64)
	submitted, submittedErr := strconv.ParseInt(r.URL.Query().Get("submission_time"), 10, 64)
	if idErr != nil || id <= 0 || submittedErr != nil || submitted < 0 {
		writeError(w, http.StatusBadRequest, "invalid_history_job", "Укажите номер задания и время отправки.")
		return
	}

	cursor := r.URL.Query().Get("cursor")
	if len(cursor) > maxHistoryCursorLength {
		writeError(w, http.StatusBadRequest, "invalid_history_cursor", "Недопустимый курсор истории.")
		return
	}
	includeRecords := r.URL.Query().Get("records") == "1"
	var details historyDetails
	var encoded json.RawMessage
	var err error
	if a.historyArchive.useIndex(cursor) {
		if a.historyArchive == nil {
			err = errHistoryCursor
		} else {
			encoded, err = a.historyArchive.cachedDetails(r.Context(), owner, historyJobKey{id, submitted}, cursor, includeRecords)
		}
	} else {
		err = a.accounting.readSnapshot(r.Context(), a.accountingFile, a.accountingBytes, cursor, func(file io.ReaderAt) error {
			key := historyJobKey{id, submitted}
			records := a.accounting.recordsForOwner(owner)
			snapshot, err := a.accounting.historySnapshot(cursor, records)
			if err != nil {
				return err
			}
			numbers := make(map[int64]int)
			var olderFields []jobDetailField
			for i := len(records) - 1; i >= 0 && records[i].offset >= snapshot.first; i-- {
				record := records[i]
				if record.offset >= snapshot.end || record.key != key ||
					(!snapshot.expanded && snapshot.isOlder(record)) {
					continue
				}
				if err := r.Context().Err(); err != nil {
					return err
				}
				line, job, err := readIndexedJob(file, record, owner)
				if err != nil {
					return err
				}
				if details.Fields == nil {
					if !snapshot.isOlder(record) {
						details.Fields = historyDetailFields(line, owner, job)
						if !includeRecords {
							break
						}
					} else if olderFields == nil {
						olderFields = historyDetailFields(line, owner, job)
					}
				}
				if !includeRecords {
					continue
				}
				details.appendExecution(line, job)
				numbers[executionTaskKey(details.Records[len(details.Records)-1].TaskNumber)]++
			}
			if details.Fields == nil {
				details.Fields = olderFields
			}
			for i := range details.Records {
				record := &details.Records[i]
				key := executionTaskKey(record.TaskNumber)
				record.RecordNumber = numbers[key]
				numbers[key]--
			}
			return nil
		})
	}
	if historyTimedOut(w, r) {
		return
	}
	switch {
	case errors.Is(err, errHistoryCursor):
		writeError(w, http.StatusConflict, "history_changed", "История изменилась. Откройте первую страницу.")
	case err != nil && !errors.Is(err, errMissingHistoryJob):
		logHistoryFailure(r.Context(), "details", err)
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "История заданий временно недоступна.")
	case encoded == nil && details.Fields == nil:
		a.jobNotVisible(r, id, "history")
		writeError(w, http.StatusNotFound, "job_not_found", "Задание не найдено.")
	default:
		if !a.sessionValid(w, r, token) {
			return
		}
		if a.shares != nil {
			w.Header().Set("X-AgeUI-Job-Sharing", "true")
		}
		if encoded != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(encoded)
		} else if includeRecords {
			writeJSON(w, http.StatusOK, details)
		} else {
			writeJSON(w, http.StatusOK, details.Fields)
		}
	}
}

func (details *historyDetails) appendExecution(line string, job historyJob) {
	columns := strings.SplitN(line, ":", 38)
	var accounting []jobDetailField
	for _, field := range historyDetailFields(line, "", job) {
		switch field.Name {
		case "slots", "granted_pe", "requested_ram", "requested_h_vmem", "requested_binding", "binding", "ru_maxrss", "maxvmem", "io", "iow", "ru_inblock", "ru_oublock", "submit_cmd", "cwd":
			accounting = append(accounting, field)
		}
	}
	details.Records = append(details.Records, historyExecution{
		Accounting: accounting,
		Node:       job.Node, Queue: job.Queue, CPUSeconds: accountingCPU(columns),
		TaskNumber: accountingTask(columns), Started: job.Started, Ended: job.Ended,
		RuntimeSeconds: accountingRuntime(columns, job), Failed: job.Failed, ExitStatus: job.ExitStatus,
	})
}

var errMissingHistoryJob = errors.New("missing history job")

func (a *historyArchive) cachedDetails(ctx context.Context, owner string, key historyJobKey, cursor string, includeRecords bool) (json.RawMessage, error) {
	snapshot, err := a.snapshot(ctx, cursor)
	if err != nil {
		return nil, err
	}
	return a.cache.get(ctx, cacheKey("details", owner, key, snapshot.end, includeRecords), 15*time.Minute, func(work context.Context) (any, error) {
		// One attempt owns the entire card, including all execution batches.
		d, err := runHistoryRead(work, a, a.db, a.pools.pageReplica, "details", func(attempt context.Context, db historyReader) (historyDetails, error) {
			return a.snapshotDetails(attempt, db, owner, key, snapshot, includeRecords)
		})
		if err != nil {
			return nil, err
		}
		if d.Fields == nil {
			return nil, errMissingHistoryJob
		}
		if !includeRecords {
			return d.Fields, nil
		}
		return d, nil
	})
}

func (a *historyArchive) snapshotDetails(ctx context.Context, db historyReader, owner string, key historyJobKey, snapshot archiveSnapshot, includeRecords bool) (historyDetails, error) {
	var details historyDetails
	numbers := make(map[int64]int)
	err := a.visitSnapshot(ctx, db, owner, key, snapshot, includeRecords, func(line string, job historyJob) {
		if details.Fields == nil {
			details.Fields = historyDetailFields(line, owner, job)
		}
		if includeRecords {
			details.appendExecution(line, job)
			numbers[executionTaskKey(details.Records[len(details.Records)-1].TaskNumber)]++
		}
	})
	if err != nil {
		return historyDetails{}, err
	}
	for i := range details.Records {
		record := &details.Records[i]
		key := executionTaskKey(record.TaskNumber)
		record.RecordNumber = numbers[key]
		numbers[key]--
	}
	return details, nil
}
