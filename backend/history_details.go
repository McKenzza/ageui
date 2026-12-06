package main

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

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
		{14, "ru_utime"}, {15, "ru_stime"}, {16, "ru_maxrss"}, {31, "project"},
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
	return fields
}

func (a *application) serveJobHistoryDetails(w http.ResponseWriter, r *http.Request, token, owner, rawID string) {
	id, idErr := strconv.ParseInt(rawID, 10, 64)
	submitted, submittedErr := strconv.ParseInt(r.URL.Query().Get("submission_time"), 10, 64)
	if idErr != nil || id <= 0 || submittedErr != nil || submitted < 0 {
		writeError(w, http.StatusBadRequest, "invalid_history_job", "Укажите номер задания и время отправки.")
		return
	}

	var fields []jobDetailField
	err := a.accounting.read(r.Context(), a.accountingFile, a.accountingBytes, func(file io.ReaderAt) error {
		key := historyJobKey{id, submitted}
		records := a.accounting.recordsForOwner(owner)
		for i := len(records) - 1; i >= 0; i-- {
			if records[i].key != key {
				continue
			}
			record, job, err := readIndexedJob(file, records[i], owner)
			if err != nil {
				return err
			}
			fields = historyDetailFields(record, owner, job)
			break
		}
		return nil
	})

	switch {
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "history_unavailable", "История заданий временно недоступна.")
	case fields == nil:
		writeError(w, http.StatusNotFound, "job_not_found", "Задание не найдено.")
	default:
		if _, signedIn := a.sessions.owner(token); !signedIn {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Войдите в систему.")
			return
		}
		writeJSON(w, http.StatusOK, fields)
	}
}
