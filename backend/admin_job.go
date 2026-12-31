package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A job ID can be reused. Bind the preview to the owner, submission,
// requested action, explicit task selection and observed state.
type adminJobPlan struct {
	SourceTasks string `json:"source_tasks,omitempty"`
	Tasks       string `json:"tasks,omitempty"`
	TaskCount   int    `json:"task_count,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Action      string `json:"action"`
	ID          int    `json:"id"`
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Submitted   string `json:"submission_time,omitempty"`
	Started     string `json:"start_time,omitempty"`
	Queue       string `json:"queue,omitempty"`
	Node        string `json:"node,omitempty"`
	Before      *int   `json:"before,omitempty"`
	After       *int   `json:"after,omitempty"`
	Status      string `json:"status"`
}

func executionJobAction(action string) bool {
	return action == "suspend-job" || action == "resume-job" || action == "reschedule-job"
}

func (p *adminJobPlan) matches(j *job) bool {
	if j == nil || (j.Tasks != "") != (p.Tasks != "") || j.Deleting || j.Name != p.Name {
		return false
	}
	p.Status = j.Status
	if p.Action == "cancel-job" && p.Started == "" {
		return (j.Waiting() || j.Status == "error" && j.StartTime == "") && j.SubmissionTime == p.Submitted
	}
	if executionJobAction(p.Action) || p.Action == "cancel-job" {
		if p.Started != j.StartTime || j.StartedAt <= 0 || j.Queue == nil || j.Node == nil {
			return false
		}
		p.Queue, p.Node, p.Submitted = *j.Queue, *j.Node, j.SubmissionTime
		if p.Action == "cancel-job" {
			return (j.Status == "running" && j.ExecutionAction == "suspend-job") || (j.Status == "suspended" && j.ExecutionAction == "resume-job")
		}
		if p.Action == "reschedule-job" {
			return canReschedule(j)
		}
		if j.ExecutionAction != p.Action {
			return false
		}
		return (p.Action == "suspend-job" && j.Status == "running") || (p.Action == "resume-job" && j.Status == "suspended")
	}
	if p.Action == "job-priority" || p.Action == "set-job-priority" {
		return j.Waiting() && j.SubmissionTime == p.Submitted
	}
	if !j.Waiting() || j.SubmissionTime != p.Submitted || (j.Status == "held" && j.OperatorHold == nil) {
		return false
	}
	return (j.OperatorHold != nil && *j.OperatorHold) == (p.Action == "release-job")
}

func (a *application) serveAdminJob(w http.ResponseWriter, r *http.Request, actor, token string) {
	form := r.PostForm
	confirm := r.URL.Path == adminConfirmPath
	invalid := func() { writeError(w, 400, "invalid_admin_action", "Некорректный запрос.") }
	stamp := "submission_time"
	deleting := form.Get("action") == "cancel-job"
	if executionJobAction(form.Get("action")) || (deleting && form.Has("start_time")) {
		stamp = "start_time"
	}
	keys := []string{"action", "id", "owner", "name", stamp}
	if deleting {
		keys = append(keys, "reason")
	}
	readPriority := form.Get("action") == "job-priority"
	setPriority := form.Get("action") == "set-job-priority"
	if form.Has("tasks") {
		if readPriority || setPriority || !validTaskSelection(form.Get("tasks")) {
			invalid()
			return
		}
		keys = append(keys, "tasks")
		if form.Has("source_tasks") {
			keys = append(keys, "source_tasks")
		}
	}
	if readPriority && confirm {
		invalid()
		return
	}
	if setPriority {
		keys = append(keys, "before", "after")
	}
	if confirm {
		keys = append(keys, "confirmation")
	}
	if len(form) != len(keys) {
		invalid()
		return
	}
	for _, k := range keys {
		if len(form[k]) != 1 || form.Get(k) == "" {
			invalid()
			return
		}
	}
	id, err := strconv.Atoi(form.Get("id"))
	plan := adminJobPlan{SourceTasks: form.Get("source_tasks"), Tasks: form.Get("tasks"), Action: form.Get("action"), ID: id, Owner: form.Get("owner"), Name: form.Get("name"), Submitted: form.Get("submission_time"), Started: form.Get("start_time")}
	if err != nil || id <= 0 || strconv.Itoa(id) != form.Get("id") || !jobActionOwner.MatchString(plan.Owner) || actor == plan.Owner || len(plan.Owner) > 255 || len(form.Get(stamp)) > 128 {
		invalid()
		return
	}
	if setPriority {
		before, ok := parsePriority(form.Get("before"))
		after, valid := parsePriority(form.Get("after"))
		if !ok || !valid || before == after {
			invalid()
			return
		}
		plan.Before, plan.After = &before, &after
	}
	if deleting {
		plan.Reason = strings.TrimSpace(form.Get("reason"))
		if !validAdminReason(plan.Reason) {
			invalid()
			return
		}
	}
	aw, _ := w.(*auditWriter)
	if aw != nil {
		aw.entry.Action = plan.Action + ".preview"
		if confirm {
			aw.entry.Action = plan.Action + ".confirm"
		}
		aw.entry.Object = jobTarget(id, plan.Tasks)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	authorized := func() bool {
		var ac access
		return a.authorizeAdmin(w, r, actor, token, false, &ac) && permissionResult(w, ac.can(jobsManageAll), nil)
	}
	if a.admin.engine == nil || !a.admin.engine.adminJobActions {
		permissionResult(w, false, nil)
		return
	}
	key := sha256.Sum256([]byte(a.clusterID + "\x00" + actor + "\x00" + token))
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Проверьте состояние задачи.")
	}
	var prior []byte
	if confirm {
		unlock := a.lockJobAction(ctx, w, id)
		if unlock == nil {
			return
		}
		defer unlock()
		prior, err = a.consumeAdminPreview(ctx, key, sha256.Sum256([]byte(form.Get("confirmation"))))
		if err != nil {
			haUnavailable(w)
			return
		}
		if prior == nil {
			conflict()
			return
		}
	}
	if !authorized() {
		return
	}
	if deleting && (a.shares == nil || a.shares.ensureInbox(ctx) != nil || a.shares.db.PingContext(ctx) != nil) {
		writeError(w, 503, "inbox_unavailable", "Уведомления недоступны.")
		return
	}
	live, err := a.liveJobs(ctx, plan.Owner)
	if err != nil {
		writeError(w, 502, "job_action_unavailable", "Состояние задачи недоступно.")
		return
	}
	targets, count := selectedJobs(live[plan.Owner], id, plan.Tasks)
	plan.TaskCount = count
	if len(targets) > 0 {
		ctx, err = a.admin.engine.prepareJobWrite(ctx, plan.Owner, plan.Tasks, targets, plan.Before)
		if err != nil {
			writeError(w, 502, "job_action_unavailable", "Состояние задачи недоступно.")
			return
		}
	}
	target := plan.matchTargets(targets)
	if target == nil {
		conflict()
		return
	}
	if readPriority || setPriority {
		value, err := a.admin.engine.assignedPriority(ctx, plan)
		if err != nil {
			writeError(w, 502, "job_action_unavailable", "Приоритет недоступен.")
			return
		}
		if readPriority {
			if !authorized() {
				return
			}
			writeJSON(w, 200, map[string]int{"priority": value})
			return
		}
		if value != *plan.Before {
			conflict()
			return
		}
	}
	data, _ := json.Marshal(plan)
	if plan.Tasks != "" {
		// Include all placements, timestamps, hold flags and execution states. The
		// response exposes only the anchor and count, never the full snapshot.
		hash := sha256.New()
		encoder := json.NewEncoder(hash)
		for i := range targets {
			_ = encoder.Encode(&targets[i])
		}
		data = hash.Sum(data)
	}
	digest := sha256.Sum256(data)
	if !authorized() {
		return
	}
	if aw != nil {
		if deleting {
			aw.entry.Reason = plan.Reason
		}
		aw.entry.Before = plan.Owner + " · " + plan.Status
		if setPriority {
			aw.entry.Before += " · " + strconv.Itoa(*plan.Before)
			aw.entry.After = strconv.Itoa(*plan.After)
		}
		if plan.Started != "" {
			aw.entry.Before += " · " + plan.Queue + "@" + plan.Node + " · " + plan.Started
		}
	}
	if !confirm {
		ticket := rand.Text()
		c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: digest, expires: time.Now().Add(adminConfirmationTTL)}
		if err := a.saveAdminPreview(ctx, key, c); err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, struct {
			adminJobPlan
			Confirmation string `json:"confirmation"`
			Expires      int64  `json:"expires"`
		}{plan, ticket, c.expires.Unix()})
		return
	}
	if !bytes.Equal(prior, digest[:]) {
		conflict()
		return
	}
	notified, err := a.applyAdminJob(ctx, plan, target.SubmittedAt)
	a.limits.securityLog(r).InfoContext(ctx, "admin_job_action", "cluster", a.clusterID, "user", actor, "owner", plan.Owner, "job_id", id, "action", plan.Action, "success", err == nil)
	if err != nil {
		if errors.Is(err, errAgentUncertain) {
			observed := a.reconcileJob(ctx, plan)
			if aw != nil {
				aw.entry.After = observed
			}
			writeError(w, 502, "job_action_uncertain", "Результат неизвестен. Проверьте состояние задачи перед повтором.")
			return
		}
		writeError(w, 502, "job_action_failed", "Grid Engine не подтвердил действие над задачей.")
		return
	}
	if !notified {
		if aw != nil {
			aw.entry.After = "notification_failed"
		}
		writeJSON(w, 200, map[string]bool{"notified": false})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// A notification failure after qdel must never trigger another cancellation.
func (a *application) applyAdminJob(ctx context.Context, plan adminJobPlan, submitted int64) (bool, error) {
	var err error
	if plan.Action == "set-job-priority" {
		err = a.admin.engine.runJobCommand(ctx, plan.ID, "qalter", "-p", strconv.Itoa(*plan.After))
	} else {
		err = a.changeJob(ctx, plan.Action, plan.ID, plan.Tasks)
	}
	if err != nil {
		return false, err
	}
	a.jobs.markChanged()
	if plan.Action == "cancel-job" {
		return a.notifyJobCancellation(ctx, plan, submitted), nil
	}
	kind := plan.Action
	switch kind {
	case "hold-job":
		kind = "hold"
	case "release-job":
		kind = "resume"
	}
	a.notifyJobAction(ctx, plan.Owner, inboxItem{Category: "jobs", Severity: "info", Kind: kind, Job: plan.ID, Submitted: submitted, Details: taskNotice(plan.Tasks)}, plan.Name)
	return true, nil
}

// One selected row must match the initiating row's timestamp. Other tasks may
// have started on different nodes or still be waiting when cancelling an array.
func (p *adminJobPlan) matchTargets(rows []job) *job {
	var anchor *job
	original := *p
	for i := range rows {
		j := &rows[i]
		check := original
		if (p.SourceTasks == "" || p.SourceTasks == j.Tasks) && check.matches(j) {
			if anchor == nil {
				*p = check
				anchor = j
			}
			continue
		}
		if p.Tasks == "" || (p.SourceTasks != "" && p.SourceTasks == j.Tasks) {
			return nil
		}
		check = original
		check.Started, check.Submitted = j.StartTime, j.SubmissionTime
		if (check.Started == "" && check.Submitted == "") || !check.matches(j) {
			return nil
		}
	}
	return anchor
}
