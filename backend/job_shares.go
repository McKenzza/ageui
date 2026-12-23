package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type sharedJob struct {
	ID             int64              `json:"id"`
	Name           string             `json:"name"`
	Owner          string             `json:"owner,omitempty"`
	SubmitCommand  *string            `json:"submit_cmd,omitempty"`
	Status         string             `json:"status"`
	Queue          *string            `json:"queue,omitempty"`
	Node           *string            `json:"node,omitempty"`
	Slots          *int               `json:"slots,omitempty"`
	Submitted      int64              `json:"submission_time"`
	Started        int64              `json:"start_time,omitempty"`
	Ended          int64              `json:"end_time,omitempty"`
	RuntimeSeconds *float64           `json:"runtime_seconds,omitempty"`
	ExitStatus     *int64             `json:"exit_status,omitempty"`
	Failed         *int64             `json:"failed,omitempty"`
	WaitingReasons []jobWaitingReason `json:"waiting_reasons,omitempty"`
}

type jobShareTarget struct {
	ID                   int64  `json:"id"`
	Submitted            string `json:"submission_time"`
	IncludeSubmitCommand bool   `json:"include_submit_cmd"`
}

func shareSubmissionTime(value string) int64 {
	value = strings.TrimSpace(value)
	if raw, err := strconv.ParseInt(value, 10, 64); err == nil {
		if stamp := accountingSeconds(raw); stamp > 0 && stamp < 253_402_300_800 {
			return stamp
		}
		return 0
	}
	if stamp := gridEngineStartTime(value); stamp > 0 {
		return stamp
	}
	for _, layout := range []string{"1/2/2006 15:04:05", "2006-01-02 15:04:05", time.ANSIC} {
		if stamp, err := time.ParseInLocation(layout, value, time.Local); err == nil && stamp.Unix() > 0 {
			return stamp.Unix()
		}
	}
	return 0
}

func (a *application) findSharedJob(ctx context.Context, key jobShareKey) (*sharedJob, error) {
	if a.jobs != nil && a.jobDetails != nil {
		jobs, _, _, _ := a.jobs.forOwner(key.owner)
		for _, current := range jobs {
			if int64(current.ID) != key.id {
				continue
			}
			if stamp := shareSubmissionTime(current.SubmissionTime); stamp != 0 && stamp != key.submitted {
				continue
			}
			fields, err := a.jobDetails(ctx, current.ID)
			if err != nil || !verifiedJobDetails(fields, key.owner, current.ID) {
				break
			}
			var submitted int64
			var command string
			var count int
			for _, field := range fields {
				switch field.Name {
				case "submission_time":
					submitted = shareSubmissionTime(field.Value)
					count++
				case "submit_cmd":
					command = field.Value
				}
			}
			if count == 1 && submitted == key.submitted {
				result := &sharedJob{
					ID: key.id, Name: current.Name, SubmitCommand: &command, Status: current.Status, Queue: current.Queue, Node: current.Node,
					Slots: &current.Slots, Submitted: submitted, Started: current.StartedAt,
				}
				if current.waiting() {
					result.WaitingReasons = summarizeJobWaiting(schedulingInfo(fields), current.Status == "held")
				}
				return result, nil
			}
			break
		}
	}

	if l := a.limits; l != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.cfg.historyTimeout)
		defer cancel()
		select {
		case l.readers <- struct{}{}:
			defer func() { <-l.readers }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if ar := a.historyArchive; ar.useIndex("") {
		snapshot, err := ar.snapshot(ctx, "")
		if err != nil {
			return nil, err
		}
		result, err := runHistoryRead(ctx, ar, ar.db, ar.pools.pageReplica, "details", func(work context.Context, db historyReader) (*sharedJob, error) {
			var result *sharedJob
			err := ar.visitSnapshot(work, db, key.owner, historyJobKey{key.id, key.submitted}, snapshot, false,
				func(line string, completed historyJob) { result = completedSharedJob(line, completed) })
			return result, err
		})
		if err != nil || result != nil {
			return result, err
		}
	}
	var result *sharedJob
	err := a.accounting.read(ctx, a.accountingFile, a.accountingBytes, func(file io.ReaderAt) error {
		records := a.accounting.recordsForOwner(key.owner)
		for i := len(records) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return err
			}
			if records[i].key != (historyJobKey{key.id, key.submitted}) {
				continue
			}
			line, completed, err := readIndexedJob(file, records[i], key.owner)
			if err != nil {
				return err
			}
			result = completedSharedJob(line, completed)
			break
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return result, err
}

func completedSharedJob(line string, completed historyJob) *sharedJob {
	columns := strings.SplitN(line, ":", 37)
	command := extendedAccountingValue(extendedAccountingFields(line), 51)
	result := &sharedJob{
		ID: completed.ID, Name: completed.Name, SubmitCommand: &command, Status: "completed", Queue: &completed.Queue, Node: &completed.Node,
		Submitted: completed.Submitted, Started: completed.Started, Ended: completed.Ended,
		RuntimeSeconds: accountingRuntime(columns, completed), ExitStatus: &completed.ExitStatus, Failed: &completed.Failed,
	}
	if len(columns) > 34 {
		if slots, err := strconv.Atoi(columns[34]); err == nil && slots >= 0 {
			result.Slots = &slots
		}
	}
	return result
}

func decodeJobShare(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "invalid_job_share", "Некорректный запрос ссылки.")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_job_share", "Некорректный запрос ссылки.")
		return false
	}
	return true
}

func (a *application) serveJobShare(w http.ResponseWriter, r *http.Request, session, owner string, resolve bool) {
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	if a.shares == nil {
		writeError(w, http.StatusServiceUnavailable, "job_share_unavailable", "Ссылки на задачи недоступны.")
		return
	}
	if resolve {
		a.resolveJobShare(w, r, ctx, session)
		return
	}

	var target jobShareTarget
	if r.Method == http.MethodGet {
		target.ID, _ = strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		target.Submitted = r.URL.Query().Get("submission_time")
	} else if !decodeJobShare(w, r, &target) {
		return
	}
	key := jobShareKey{owner: owner, id: target.ID, submitted: shareSubmissionTime(target.Submitted)}
	if key.id <= 0 || key.submitted <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_job_share", "Укажите номер задачи и время отправки.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		status, err := a.shares.status(ctx, key, time.Now())
		switch {
		case errors.Is(err, sql.ErrNoRows):
			w.WriteHeader(http.StatusNoContent)
		case err != nil:
			writeJobShareFailure(w, ctx, "status", err)
		default:
			writeJSON(w, http.StatusOK, status)
		}
	case http.MethodDelete:
		removed, err := a.shares.revoke(ctx, key)
		if err != nil {
			writeJobShareFailure(w, ctx, "revoke", err)
			return
		}
		if removed {
			a.monitor.share("revoke")
		}
		a.limits.securityLog(r).InfoContext(ctx, "job_share", "operation", "revoke", "job_id", key.id, "removed", removed)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		job, err := a.findSharedJob(ctx, key)
		if err != nil {
			writeJobShareFailure(w, ctx, "job_lookup", err)
			return
		}
		if job == nil {
			a.jobNotVisible(r, key.id, "share")
			writeError(w, http.StatusNotFound, "job_not_found", "Задача не найдена.")
			return
		}
		if !a.sessionValid(w, r, session) || !a.confirmPermission(w, r, owner, jobsShareOwn) {
			return
		}
		job.Owner = owner
		if !target.IncludeSubmitCommand {
			job.SubmitCommand = nil
		}
		token, expires, err := a.shares.create(ctx, key, job, time.Now())
		if err != nil {
			writeJobShareFailure(w, ctx, "create", err)
			return
		}
		a.monitor.share("create")
		a.limits.securityLog(r).InfoContext(ctx, "job_share", "operation", "create", "job_id", key.id, "includes_submit_command", job.SubmitCommand != nil)
		writeJSON(w, http.StatusCreated, struct {
			Token string `json:"token"`
			jobShareStatus
		}{token, jobShareStatus{Expires: expires, LinkID: jobShareHash(token)}})
	}
}

func (a *application) resolveJobShare(w http.ResponseWriter, r *http.Request, ctx context.Context, session string) {
	var request struct {
		Token string `json:"token"`
	}
	if !decodeJobShare(w, r, &request) {
		return
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(request.Token)
	if len(request.Token) != 22 || err != nil || len(raw) != 16 {
		a.monitor.share("unavailable")
		writeError(w, http.StatusNotFound, "job_share_not_found", "Ссылка недоступна.")
		return
	}
	hash := jobShareHash(request.Token)
	share, err := a.shares.find(ctx, hash, time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		a.monitor.share("unavailable")
		writeError(w, http.StatusNotFound, "job_share_not_found", "Ссылка недоступна.")
		return
	}
	if err != nil {
		writeJobShareFailure(w, ctx, "resolve", err)
		return
	}
	// The saved summary keeps the link useful after accounting rotates or the scheduler is unavailable.
	lookup, cancel := context.WithTimeout(ctx, metricsTimeout)
	job, err := a.findSharedJob(lookup, share.key)
	cancel()
	if err != nil {
		logJobShareFailure(ctx, "job_lookup", err)
	}
	saved := job == nil || err != nil
	if saved {
		job = &share.job
	}
	job.Owner = share.key.owner
	// Links created before the share dialog disclosed this field keep their original scope.
	if share.job.SubmitCommand == nil || job.SubmitCommand == nil || *job.SubmitCommand == "" {
		job.SubmitCommand = share.job.SubmitCommand
	}
	if !a.sessionValid(w, r, session) {
		return
	}
	// The link may have expired or been revoked while looking up the job.
	err = a.shares.valid(ctx, hash, time.Now())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.monitor.share("unavailable")
		writeError(w, http.StatusNotFound, "job_share_not_found", "Ссылка недоступна.")
	case err != nil:
		writeJobShareFailure(w, ctx, "resolve", err)
	default:
		a.monitor.share("resolve")
		writeJSON(w, http.StatusOK, struct {
			Job     *sharedJob `json:"job"`
			Expires int64      `json:"expires_at"`
			Saved   bool       `json:"using_saved_data"`
		}{job, share.expires, saved})
	}
}

func writeJobShareFailure(w http.ResponseWriter, ctx context.Context, operation string, err error) {
	logJobShareFailure(ctx, operation, err)
	writeError(w, http.StatusServiceUnavailable, "job_share_unavailable", "Ссылки на задачи временно недоступны.")
}
