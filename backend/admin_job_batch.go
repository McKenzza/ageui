package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// A batch addresses at most one explicit row per job ID. Never combine
// overlapping array ranges or infer a whole-array command from a bare ID.
type jobBatchItem struct {
	Target    string       `json:"target"`
	State     string       `json:"state"`
	Plan      adminJobPlan `json:"plan"`
	submitted int64
}

func parseJobBatch(form url.Values, confirm bool) ([]jobBatchItem, bool) {
	action := form.Get("action")
	fields := 3
	if form.Get("batch") != "jobs" || len(form["batch"]) != 1 || len(form["action"]) != 1 || len(form["job"]) < 1 || len(form["job"]) > 64 {
		return nil, false
	}
	reason := strings.TrimSpace(form.Get("reason"))
	if action == "cancel-job" {
		fields++
		if len(form["reason"]) != 1 || !validAdminReason(reason) {
			return nil, false
		}
	} else if action != "hold-job" && action != "release-job" && !executionJobAction(action) {
		return nil, false
	}
	if confirm {
		fields++
		if len(form["confirmation"]) != 1 || form.Get("confirmation") == "" {
			return nil, false
		}
	}
	if len(form) != fields {
		return nil, false
	}
	seen := map[int]bool{}
	var items []jobBatchItem
	for _, raw := range form["job"] {
		number, tasks, array := strings.Cut(raw, ".")
		id, err := strconv.Atoi(number)
		if err != nil || id <= 0 || strconv.Itoa(id) != number || seen[id] || (array && parseTaskSpan(tasks).total == 0) {
			return nil, false
		}
		seen[id] = true
		items = append(items, jobBatchItem{Target: raw, State: "jobBatchSkipped", Plan: adminJobPlan{Action: action, ID: id, Tasks: tasks, SourceTasks: tasks, Reason: reason}})
	}
	return items, true
}

func (item *jobBatchItem) resolve(actor, owner string, rows []job) {
	if owner == actor || !jobActionOwner.MatchString(owner) || len(owner) > 255 {
		return
	}
	p := &item.Plan
	selected, count := selectedJobs(rows, p.ID, p.Tasks)
	if len(selected) != 1 {
		return
	}
	j := selected[0]
	if j.Name == "" || j.Tasks != p.Tasks {
		return
	}
	p.Owner, p.Name, p.TaskCount = owner, j.Name, count
	if executionJobAction(p.Action) || p.Action == "cancel-job" && (j.Status == "running" || j.Status == "suspended") {
		p.Started = j.StartTime
		if p.Started == "" {
			return
		}
	} else {
		p.Submitted = j.SubmissionTime
		if p.Submitted == "" {
			return
		}
	}
	if p.matches(&j) {
		item.State = "batchReady"
		item.submitted = j.SubmittedAt
	}
}

func (a *application) serveJobBatch(w http.ResponseWriter, r *http.Request, actor, token string) {
	aw, ok := w.(*auditWriter)
	if !ok || a.shares == nil || a.auditDays <= 0 || a.admin.engine == nil || !a.admin.engine.adminJobActions {
		permissionResult(w, false, nil)
		return
	}
	confirm := r.URL.Path == adminConfirmPath
	items, ok := parseJobBatch(r.PostForm, confirm)
	if !ok {
		writeError(w, 400, "invalid_admin_action", "Некорректный запрос.")
		return
	}
	action := items[0].Plan.Action
	aw.entry.Action = "job-batch.preview"
	aw.entry.Object = action
	aw.entry.Before = strconv.Itoa(len(items))
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	authorize := func() bool {
		var ac access
		return a.authorizeAdmin(w, r.WithContext(ctx), actor, token, false, &ac) && permissionResult(w, ac.can(jobsManageAll), nil)
	}
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	key := sha256.Sum256([]byte(a.clusterID + "\x00" + actor + "\x00" + token))
	var prior []byte
	var err error
	if confirm {
		aw.entry.Action = "job-batch.confirm"
		prior, err = a.consumeAdminPreview(ctx, key, sha256.Sum256([]byte(r.PostForm.Get("confirmation"))))
		if err != nil {
			haUnavailable(w)
			return
		}
		if prior == nil {
			conflict()
			return
		}
	}
	if !authorize() {
		return
	}
	if action == "cancel-job" && (a.shares.ensureInbox(ctx) != nil || a.shares.db.PingContext(ctx) != nil) {
		haUnavailable(w)
		return
	}
	live, err := a.liveJobs(ctx, "*")
	if err != nil {
		writeError(w, 502, "job_action_unavailable", "Состояние задач недоступно.")
		return
	}
	owners := make(map[int]string)
	groups := make(map[int][]job)
	for _, item := range items {
		groups[item.Plan.ID] = nil
	}
	for owner, list := range live {
		for _, j := range list {
			if _, wanted := groups[j.ID]; !wanted {
				continue
			}
			if prev, exists := owners[j.ID]; exists && prev != owner {
				owners[j.ID] = ""
			} else {
				owners[j.ID] = owner
			}
			groups[j.ID] = append(groups[j.ID], j)
		}
	}
	ready := 0
	report := batchReport{batchSpec: batchSpec{Scope: "jobs", Action: action}, ID: "job-" + rand.Text(), Started: time.Now().Unix(), Results: map[string]string{}}
	for i := range items {
		id := items[i].Plan.ID
		items[i].resolve(actor, owners[id], groups[id])
		report.Results[items[i].Target] = items[i].State
		if items[i].State == "batchReady" {
			ready++
		}
	}
	if !authorize() {
		return
	}
	data, _ := json.Marshal(items)
	digest := sha256.Sum256(data)
	if !confirm {
		ticket := ""
		if ready > 0 {
			ticket = rand.Text()
		}
		c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: digest, expires: time.Now().Add(adminConfirmationTTL)}
		if err := a.saveAdminPreview(ctx, key, c); err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, struct {
			Items        []jobBatchItem `json:"items"`
			Confirmation string         `json:"confirmation"`
			Expires      int64          `json:"expires"`
		}{items, ticket, c.expires.Unix()})
		return
	}
	if ready == 0 || !bytes.Equal(prior, digest[:]) {
		conflict()
		return
	}
	run, stop := context.WithTimeout(context.Background(), batchTimeout)
	unlock, err := a.lockAdminAction(run)
	if err != nil || unlock == nil {
		stop()
		if err != nil {
			haUnavailable(w)
		} else {
			conflict()
		}
		return
	}
	if err := a.shares.saveBatch(ctx, actor, report); err != nil {
		unlock()
		stop()
		haUnavailable(w)
		return
	}
	aw.entry.Object, aw.entry.After = report.ID, action
	entry := aw.entry
	writeJSON(w, 202, report)
	go func() {
		defer stop()
		defer unlock()
		a.runJobBatch(run, entry, token, items, report)
	}()
}

func (a *application) runJobBatch(ctx context.Context, entry auditEntry, token string, items []jobBatchItem, report batchReport) {
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		if item.State != "batchReady" {
			continue
		}
		e := entry
		e.Time = time.Now().Unix()
		e.Action = item.Plan.Action + ".confirm"
		e.Object = item.Target
		e.Before = item.Plan.Owner + " · " + item.Plan.Status
		e.After = report.ID
		e.Reason = item.Plan.Reason
		e.Result = "denied"
		state := a.runJobBatchItem(ctx, &e, token, item)
		report.Results[item.Target] = state
		a.shares.recordAudit(ctx, &auditWriter{entry: e})
		if err := a.shares.saveBatch(ctx, entry.User, report); err != nil {
			slog.Error("job_batch_progress_failed", "id", report.ID)
			return
		}
	}
	report.Finished = true
	if err := a.shares.saveBatch(ctx, entry.User, report); err != nil {
		slog.Error("job_batch_finish_failed", "id", report.ID)
	}
}

func (a *application) runJobBatchItem(parent context.Context, e *auditEntry, token string, item jobBatchItem) string {
	ctx, cancel := context.WithTimeout(parent, 2*gridEngineTimeout)
	defer cancel()
	p := item.Plan
	unlock, err := a.acquireJobAction(ctx, p.ID)
	if err != nil || unlock == nil {
		return "jobBatchSkipped"
	}
	defer unlock()
	authorized := func() bool {
		ac, err := a.adminAccess(ctx, e.User, token, false, e)
		return err == nil && ac.roles != 0 && ac.can(jobsManageAll)
	}
	if !authorized() {
		return "accessDenied"
	}
	live, err := a.liveJobs(ctx, p.Owner)
	if err != nil {
		e.Result = "failed"
		return "jobActionFailed"
	}
	current := jobBatchItem{Plan: adminJobPlan{ID: p.ID, Action: p.Action, Reason: p.Reason, Tasks: p.Tasks, SourceTasks: p.Tasks}}
	current.resolve(e.User, p.Owner, live[p.Owner])
	if current.State != "batchReady" || current.Plan != p {
		return "jobActionChanged"
	}
	if !authorized() {
		return "accessDenied"
	}
	if p.Action == "cancel-job" && a.shares.db.PingContext(ctx) != nil {
		e.Result = "failed"
		return "jobBatchSkipped"
	}
	notified, err := a.applyAdminJob(ctx, p, item.submitted)
	if err != nil {
		if errors.Is(err, errAgentUncertain) {
			e.After += " · " + a.reconcileJob(ctx, p)
		}
		e.Result = "failed"
		return "jobBatchUncertain"
	}
	e.Result = "success"
	if !notified {
		e.After += " · notification_failed"
		return "jobCancelNoticeFailed"
	}
	return "auditSuccess"
}
