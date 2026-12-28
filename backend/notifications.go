package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// A missing row means that the user has not opted in.
const notificationSchema = `CREATE TABLE IF NOT EXISTS ageui_notification_preferences (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, address TEXT NOT NULL, source TEXT NOT NULL,
 preferences TEXT NOT NULL, updated BIGINT NOT NULL, PRIMARY KEY(cluster_id,owner))`

type servicePreferences struct {
	Data           *bool `json:"serviceData,omitempty"`
	Infrastructure *bool `json:"serviceInfrastructure,omitempty"`
	Certificates   *bool `json:"serviceCertificates,omitempty"`
}

func (n servicePreferences) subscribed(p permission, inbox bool) bool {
	var value *bool
	switch p {
	case notificationsData:
		value = n.Data
	case notificationsInfrastructure:
		value = n.Infrastructure
	case notificationsCertificates:
		value = n.Certificates
	default:
		return false
	}
	if value == nil {
		return inbox
	}
	return *value
}

type jobNotifications struct {
	Announcements bool `json:"announcements,omitempty"`
	servicePreferences
	favoriteNotifications
	Held        bool   `json:"held"`
	Suspended   bool   `json:"suspended"`
	Resumed     bool   `json:"resumed"`
	Actions     bool   `json:"actions"`
	Language    string `json:"language,omitempty"`
	Started     bool   `json:"started"`
	Succeeded   bool   `json:"succeeded"`
	Failed      bool   `json:"failed"`
	ErrorState  bool   `json:"errorState"`
	WaitMinutes int    `json:"waitMinutes"`
	RunMinutes  int    `json:"runMinutes"`
}

func (n jobNotifications) valid() bool {
	if n.Language != "" && n.Language != "en" && notificationTranslations[n.Language] == nil {
		return false
	}
	return n.WaitMinutes >= 0 && n.WaitMinutes <= 525600 && n.RunMinutes >= 0 && n.RunMinutes <= 525600
}

type subscription struct {
	watchTicket string
	jobNotifications
	emailAddress
	updated int64
}

func (s *jobShareStore) subscriptions(ctx context.Context, owner string) (map[string]subscription, error) {
	q := `SELECT owner,address,source,preferences,updated FROM ageui_notification_preferences WHERE cluster_id=$1`
	args := []any{s.cluster}
	if owner != "" {
		q += " AND owner=$2"
		args = append(args, owner)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]subscription)
	for rows.Next() {
		var user, data string
		var sub subscription
		if err = rows.Scan(&user, &sub.Address, &sub.Source, &data, &sub.updated); err != nil {
			return nil, err
		}
		if mailbox(sub.Address) && json.Unmarshal([]byte(data), &sub.jobNotifications) == nil && sub.valid() {
			result[user] = sub
		}
	}
	return result, rows.Err()
}

func (a *application) saveNotifications(w http.ResponseWriter, r *http.Request, owner, token string) {
	if a.mailer == nil || a.shares == nil {
		http.NotFound(w, r)
		return
	}
	form := r.PostForm
	var n *jobNotifications
	decoder := json.NewDecoder(strings.NewReader(form.Get("notifications")))
	decoder.DisallowUnknownFields()
	if len(form) != 2 || len(form["user"]) != 1 || len(form["notifications"]) != 1 || decoder.Decode(&n) != nil || n == nil || decoder.Decode(new(any)) != io.EOF || !n.valid() {
		writeError(w, 400, "invalid_profile", "Некорректные настройки уведомлений.")
		return
	}
	if !a.allowServicePreferences(w, r, owner, n.servicePreferences) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	// Email is opt-in. Avoid keeping an address solely for disabled flags.
	if n.Data != nil && !*n.Data {
		n.Data = nil
	}
	if n.Infrastructure != nil && !*n.Infrastructure {
		n.Infrastructure = nil
	}
	if n.Certificates != nil && !*n.Certificates {
		n.Certificates = nil
	}
	s := a.shares
	var err error
	if *n == (jobNotifications{Language: n.Language}) {
		_, err = s.db.ExecContext(ctx, "DELETE FROM ageui_notification_preferences WHERE cluster_id=$1 AND owner=$2", s.cluster, owner)
	} else {
		var email emailAddress
		email, _, err = a.sessionEmail(ctx, token)
		if err == nil {
			if !mailbox(email.Address) {
				writeError(w, 409, "email_missing", "Адрес не найден.")
				return
			}
			data, _ := json.Marshal(n)
			_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_notification_preferences(cluster_id,owner,address,source,preferences,updated)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(cluster_id,owner) DO UPDATE SET address=excluded.address,source=excluded.source,preferences=excluded.preferences,updated=excluded.updated`, s.cluster, owner, email.Address, email.Source, string(data), time.Now().Unix())
		}
	}
	if err != nil {
		writeError(w, 503, "profile_unavailable", "Настройки недоступны.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Stop delivery to an obsolete or no longer verified mailbox on sign-in.
func (a *application) checkNotificationAddress(ctx context.Context, owner string, email emailAddress) {
	if a.mailer == nil || a.shares == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	s := a.shares
	_, err := s.db.ExecContext(ctx, `DELETE FROM ageui_notification_preferences WHERE cluster_id=$1 AND owner=$2 AND address<>$3`, s.cluster, owner, email.Address)
	if err == nil {
		_, err = s.db.ExecContext(ctx, "DELETE FROM ageui_job_watches WHERE cluster_id=$1 AND owner=$2 AND channel IN ('email','queued') AND address<>$3", s.cluster, owner, email.Address)
	}
	if err != nil {
		a.emailDBError("notification_address_check_failed")
	}
}

// Queue the result on the API replica that ran the command. Only the normal
// delivery worker talks to SMTP, including when another replica is leader.
func (a *application) notifyJobAction(parent context.Context, owner string, item inboxItem, name string) {
	a.notifyInbox(parent, owner, item)
	a.emailJobAction(parent, owner, item, name, "")
}

// Operator cancellations always go to the owner's inbox, even when routine
// action updates are muted. Never repeat qdel to recover a delivery failure.
func (a *application) notifyJobCancellation(parent context.Context, plan adminJobPlan, submitted int64) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	fields := map[string]string{"name": plan.Name, "reason": plan.Reason}
	if plan.Tasks != "" {
		fields["tasks"] = plan.Tasks
	}
	details, _ := json.Marshal(fields)
	item := inboxItem{Category: "jobs", Severity: "info", Kind: plan.Action, Job: plan.ID, Submitted: submitted, Details: details}
	err := a.shares.addInbox(ctx, plan.Owner, item)
	if err != nil {
		a.shares.notificationMetrics().fail("write")
		slog.Warn("inbox_write_failed", "kind", item.Kind)
	}
	a.emailJobAction(parent, plan.Owner, item, plan.Name, plan.Reason)
	return err == nil
}

func (a *application) emailJobAction(parent context.Context, owner string, item inboxItem, name, reason string) {
	if a.mailer == nil || a.shares == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), time.Second)
	defer cancel()
	subs, err := a.shares.subscriptions(ctx, owner)
	if err != nil {
		a.emailDBError("notification_preferences_read_failed")
		return
	}
	if !subs[owner].Actions {
		return
	}
	action := item.Kind
	switch action {
	case "resume":
		action = "release"
	case "cancel-job":
		action = "cancel"
	case "suspend-job":
		action = "suspend"
	case "set-job-priority":
		action = "priority change"
	case "reschedule-job":
		action = "reschedule"
	case "resume-job":
		action = "resume"
	}
	failed := item.Severity == "error"
	event := action + " request accepted"
	if failed {
		event = action + " not confirmed"
	}
	var details struct {
		Tasks string `json:"tasks"`
	}
	if len(item.Details) > 0 {
		_ = json.Unmarshal(item.Details, &details)
	}
	mail := make(jobMail)
	mail.add(owner, jobNotice{tasks: details.Tasks, id: int64(item.Job), submitted: item.Submitted, name: name, event: event, actionFailed: failed, reason: reason})
	if err = a.shares.enqueue(ctx, subs, mail, "", nil, time.Now(), a.origin); err != nil {
		a.emailDBError("notification_enqueue_failed")
	}
}

func (n *servicePreferences) restrict(grants map[permission]bool) {
	if !grants[notificationsData] {
		n.Data = nil
	}
	if !grants[notificationsInfrastructure] {
		n.Infrastructure = nil
	}
	if !grants[notificationsCertificates] {
		n.Certificates = nil
	}
}

func (a *application) allowServicePreferences(w http.ResponseWriter, r *http.Request, owner string, n servicePreferences) bool {
	if n == (servicePreferences{}) {
		return true
	}
	ac, err := a.noticeAccess(r.Context(), owner, true)
	return permissionResult(w, (n.Data == nil || ac.can(notificationsData)) && (n.Infrastructure == nil || ac.can(notificationsInfrastructure)) && (n.Certificates == nil || ac.can(notificationsCertificates)), err)
}
