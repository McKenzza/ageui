package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// A job ID can be reused. Bind the preview to the owner, submission,
// requested action and observed state. Never apply an ID-wide hold to an array.
type adminJobPlan struct {
	Action    string `json:"action"`
	ID        int    `json:"id"`
	Owner     string `json:"owner"`
	Name      string `json:"name"`
	Submitted string `json:"submission_time"`
	Status    string `json:"status"`
}

func (a *application) serveAdminJob(w http.ResponseWriter, r *http.Request, actor, token string) {
	form := r.PostForm
	confirm := r.URL.Path == adminConfirmPath
	invalid := func() { writeError(w, 400, "invalid_admin_action", "Некорректный запрос.") }
	keys := []string{"action", "id", "owner", "name", "submission_time"}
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
	plan := adminJobPlan{Action: form.Get("action"), ID: id, Owner: form.Get("owner"), Name: form.Get("name"), Submitted: form.Get("submission_time")}
	if err != nil || id <= 0 || strconv.Itoa(id) != form.Get("id") || !jobActionOwner.MatchString(plan.Owner) || actor == plan.Owner || len(plan.Owner) > 255 || len(plan.Submitted) > 128 {
		invalid()
		return
	}
	aw, _ := w.(*auditWriter)
	if aw != nil {
		aw.entry.Action = plan.Action + ".preview"
		if confirm {
			aw.entry.Action = plan.Action + ".confirm"
		}
		aw.entry.Object = strconv.Itoa(id)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	authorized := func() bool {
		var ac access
		return a.authorizeAdmin(w, r, actor, token, false, &ac) && permissionResult(w, ac.can(jobsManageAll), nil)
	}
	if a.admin.engine == nil || !a.admin.engine.operatorHolds {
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
	live, err := a.liveJobs(ctx, plan.Owner)
	if err != nil {
		writeError(w, 502, "job_action_unavailable", "Состояние задачи недоступно.")
		return
	}
	var target *job
	for _, j := range live[plan.Owner] {
		if j.ID != id {
			continue
		}
		if target != nil {
			conflict()
			return
		}
		target = &j
	}
	if target == nil || target.Tasks != "" || target.Deleting || !target.waiting() || target.Name != plan.Name || target.SubmissionTime != plan.Submitted {
		conflict()
		return
	}
	held := target.OperatorHold
	if (target.Status == "held" && held == nil) || (held != nil && *held) != (plan.Action == "release-job") {
		conflict()
		return
	}
	plan.Status = target.Status
	data, _ := json.Marshal(plan)
	digest := sha256.Sum256(data)
	if !authorized() {
		return
	}
	if aw != nil {
		aw.entry.Before = plan.Owner + " · " + plan.Status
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
	err = a.changeJob(ctx, plan.Action, id)
	a.limits.securityLog(r).InfoContext(ctx, "admin_job_action", "cluster", a.clusterID, "user", actor, "owner", plan.Owner, "job_id", id, "action", plan.Action, "success", err == nil)
	if err != nil {
		writeError(w, 502, "job_action_failed", "Grid Engine не подтвердил действие над задачей.")
		return
	}
	a.jobs.markChanged()
	kind := "hold"
	if plan.Action == "release-job" {
		kind = "resume"
	}
	a.notifyJobAction(ctx, plan.Owner, inboxItem{Category: "jobs", Severity: "info", Kind: kind, Job: id, Submitted: target.SubmittedAt}, plan.Name)
	w.WriteHeader(http.StatusNoContent)
}
