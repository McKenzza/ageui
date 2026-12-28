package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// The read-only qstat filter must use a literal account name.
var jobActionOwner = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

type jobActionRequest struct {
	Action         string `json:"action"`
	Name           string `json:"name"`
	SubmissionTime string `json:"submission_time"`
	StartTime      string `json:"start_time"`
}

func (request jobActionRequest) matches(job job, id int) bool {
	return job.ID == id && job.Name == request.Name &&
		(request.SubmissionTime == "" || job.SubmissionTime == request.SubmissionTime) &&
		(request.StartTime == "" || job.StartTime == request.StartTime)
}

func (request jobActionRequest) allowed(job job) bool {
	if job.Deleting {
		return false
	}
	if request.Action == "cancel" {
		return true
	}
	return job.waiting() && job.UserHold != nil && *job.UserHold == (request.Action == "resume")
}

func (g *gridEngine) changeJob(ctx context.Context, action string, id int) error {
	if id <= 0 {
		return fmt.Errorf("invalid job target")
	}
	var name string
	var args []string
	switch action {
	case "suspend-job":
		name, args = "qmod", []string{"-sj"}
	case "resume-job":
		name, args = "qmod", []string{"-usj"}
	case "reschedule-job":
		name, args = "qmod", []string{"-rj"}
	case "hold-job":
		name, args = "qhold", []string{"-h", "o"}
	case "release-job":
		name, args = "qrls", []string{"-h", "o"}
	case "hold":
		name, args = "qhold", []string{"-h", "u"}
	case "resume":
		name, args = "qrls", []string{"-h", "u"}
	case "cancel", "cancel-job":
		name = "qdel"
	default:
		return fmt.Errorf("invalid job action")
	}
	return g.runJobCommand(ctx, id, name, args...)
}

func (g *gridEngine) runJobCommand(ctx context.Context, id int, name string, args ...string) error {
	// A user selector can broaden a mutation to other jobs owned by that
	// account. The caller has verified the target owner and supplies one ID only.
	args = append(args, strconv.Itoa(id))
	command := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), name), args...)
	command.Env = g.env
	return g.runCommand(ctx, command.Path, command.Run)
}

func (a *application) serveJobAction(w http.ResponseWriter, r *http.Request, token, owner, rawID string) {
	id, err := strconv.Atoi(rawID)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "job_not_found", "Задача не найдена.")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, "invalid_job_action", "Некорректное действие над задачей.")
		return
	}
	var request jobActionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF ||
		(request.Action != "hold" && request.Action != "resume" && request.Action != "cancel") {
		writeError(w, http.StatusBadRequest, "invalid_job_action", "Некорректное действие над задачей.")
		return
	}
	aw, _ := w.(*auditWriter)
	if aw != nil {
		aw.entry.Action = request.Action
	}
	logger := a.limits.securityLog(r).With("job_id", id, "action", request.Action)
	if !jobActionOwner.MatchString(owner) {
		a.monitor.deny("action")
		logger.WarnContext(r.Context(), "grid_engine_job_action", "result", "invalid_owner")
		writeError(w, http.StatusForbidden, "forbidden", "Запрос отклонён.")
		return
	}
	jobs, _, _, _ := a.jobs.forOwner(owner)
	if !slices.ContainsFunc(jobs, func(job job) bool { return job.ID == id }) {
		a.monitor.deny("action")
		logger.InfoContext(r.Context(), "grid_engine_job_action", "result", "not_visible")
		writeError(w, http.StatusNotFound, "job_not_found", "Задача не найдена.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	unlock := a.lockJobAction(ctx, w, id)
	if unlock == nil {
		return
	}
	defer unlock()
	live, err := a.liveJobs(ctx, owner)
	if err != nil {
		logger.WarnContext(r.Context(), "grid_engine_job_action", "result", "lookup_failed", "timeout", ctx.Err() == context.DeadlineExceeded)
		writeError(w, http.StatusBadGateway, "job_action_unavailable", "Не удалось проверить состояние задачи.")
		return
	}
	if !slices.ContainsFunc(live[owner], func(job job) bool { return job.ID == id }) {
		logger.WarnContext(r.Context(), "grid_engine_job_action", "result", "not_found")
		writeError(w, http.StatusNotFound, "job_not_found", "Задача не найдена.")
		return
	}
	if !slices.ContainsFunc(live[owner], func(job job) bool { return request.matches(job, id) && request.allowed(job) }) {
		logger.InfoContext(r.Context(), "grid_engine_job_action", "result", "job_changed")
		writeError(w, http.StatusConflict, "job_action_conflict", "Состояние задачи изменилось. Обновите список.")
		return
	}
	if !a.sessionValid(w, r, token) || !a.confirmPermission(w, r, owner, jobsManageOwn) {
		return
	}
	notice := inboxItem{Category: "jobs", Severity: "info", Kind: request.Action, Job: id}
	for _, j := range live[owner] {
		if request.matches(j, id) {
			notice.Submitted = j.SubmittedAt
			if aw != nil {
				aw.entry.Before = j.Status
			}
			break
		}
	}
	if err := a.changeJob(ctx, request.Action, id); err != nil {
		notice.Severity = "error"
		a.notifyJobAction(ctx, owner, notice, request.Name)
		logger.WarnContext(r.Context(), "grid_engine_job_action", "result", "command_failed", "timeout", ctx.Err() == context.DeadlineExceeded)
		writeError(w, http.StatusBadGateway, "job_action_failed", "Grid Engine не подтвердил действие над задачей.")
		return
	}
	a.jobs.markChanged()
	// Only record observed states. A successful command need not have taken effect yet.
	if aw != nil {
		lookup, stop := context.WithTimeout(ctx, 2*time.Second)
		current, err := a.liveJobs(lookup, owner)
		stop()
		if err == nil {
			aw.entry.After = "absent"
			for _, j := range current[owner] {
				if request.matches(j, id) {
					aw.entry.After = j.Status
					break
				}
			}
		}
	}
	a.notifyJobAction(ctx, owner, notice, request.Name)
	logger.InfoContext(r.Context(), "grid_engine_job_action", "result", "success")
	w.WriteHeader(http.StatusNoContent)
}

func (a *application) lockJobAction(ctx context.Context, w http.ResponseWriter, id int) func() {
	if _, busy := a.jobActions.LoadOrStore(id, struct{}{}); busy {
		writeError(w, http.StatusConflict, "job_action_conflict", "Другое действие над задачей ещё выполняется.")
		return nil
	}
	release := func() { a.jobActions.Delete(id) }

	if a.ha != nil {
		// The single bigint key space is separate from the two-key election locks.
		tx, err := a.ha.actions.BeginTx(ctx, nil)
		if err != nil {
			release()
			haUnavailable(w)
			return nil
		}

		var acquired bool
		if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,$2))", a.ha.cluster, id).Scan(&acquired); err != nil {
			tx.Rollback()
			release()
			haUnavailable(w)
			return nil
		}
		if !acquired {
			writeError(w, http.StatusConflict, "job_action_conflict", "Другое действие над задачей ещё выполняется.")
			tx.Rollback()
			release()
			return nil
		}
		return func() { tx.Rollback(); release() }
	}
	return release
}
