package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const announcementSchema = `CREATE TABLE IF NOT EXISTS ageui_announcements(
 cluster_id TEXT NOT NULL,id TEXT NOT NULL,revision TEXT NOT NULL,content TEXT NOT NULL,
 starts BIGINT NOT NULL,ends BIGINT NOT NULL,draft BOOLEAN NOT NULL,finished BOOLEAN NOT NULL DEFAULT FALSE,
 everyone BOOLEAN NOT NULL DEFAULT FALSE,published BOOLEAN NOT NULL DEFAULT FALSE, PRIMARY KEY(cluster_id,id))`
const receiptSchema = `CREATE TABLE IF NOT EXISTS ageui_receipts(
 cluster_id TEXT NOT NULL,revision TEXT NOT NULL,owner TEXT NOT NULL,
 seen BIGINT NOT NULL DEFAULT 0, acknowledged BIGINT NOT NULL DEFAULT 0,
 pending BOOLEAN NOT NULL,PRIMARY KEY(cluster_id,revision,owner))`

type announcementContent struct {
	Reminder bool     `json:"reminder,omitempty"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Level    string   `json:"level"`
	Audience string   `json:"audience"`
	Targets  []string `json:"targets"`
	Banner   bool     `json:"banner"`
	Require  bool     `json:"require"`
	Email    bool     `json:"email"`
}
type announcement struct {
	announcementContent
	ID           string `json:"id"`
	Revision     string `json:"revision"`
	Starts       int64  `json:"starts"`
	Ends         int64  `json:"ends"`
	Draft        bool   `json:"draft"`
	Finished     bool   `json:"finished"`
	Published    bool   `json:"published"`
	Seen         int64  `json:"seen"`
	Acknowledged int64  `json:"acknowledged"`
}
type receipt struct {
	Owner        string `json:"owner"`
	Seen         int64  `json:"seen"`
	Acknowledged int64  `json:"acknowledged"`
}

func validAnnouncementQueues(targets, configured []string) bool {
	for _, target := range targets {
		if !slices.Contains(configured, target) {
			return false
		}
	}
	return true
}

func (n announcement) valid(now int64) bool {
	if strings.TrimSpace(n.Title) == "" || len(n.Title) > 512 || strings.ContainsAny(n.Title, "\r\n\x00") || strings.TrimSpace(n.Body) == "" || len(n.Body) > 16000 || strings.ContainsRune(n.Body, 0) || n.Starts <= 0 || n.Ends <= max(now, n.Starts) || n.Ends > 253402300799 || !slices.Contains([]string{"info", "warning", "error"}, n.Level) {
		return false
	}
	if n.Audience == "all" {
		return len(n.Targets) == 0
	}
	if n.Audience != "roles" && n.Audience != "queues" || len(n.Targets) == 0 || len(n.Targets) > 64 {
		return false
	}
	for _, v := range n.Targets {
		if v == "" || len(v) > 256 || strings.ContainsAny(v, " \t\r\n@\x00") || n.Audience == "roles" && !slices.Contains([]string{"user", "manager", "operator"}, v) {
			return false
		}
	}
	return true
}

const announcementFields = "a.id,a.revision,a.content,a.starts,a.ends,a.draft,a.finished,a.published"

func scanAnnouncement(row interface{ Scan(...any) error }) (announcement, error) {
	var n announcement
	var raw string
	err := row.Scan(&n.ID, &n.Revision, &raw, &n.Starts, &n.Ends, &n.Draft, &n.Finished, &n.Published, &n.Seen, &n.Acknowledged)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &n.announcementContent)
	}
	return n, err
}

func (s *jobShareStore) announcements(ctx context.Context, owner string, now int64) ([]announcement, error) {
	q := "SELECT " + announcementFields + ",0,0 FROM ageui_announcements a WHERE a.cluster_id=$1 ORDER BY a.finished,a.starts DESC LIMIT 200"
	args := []any{s.cluster}
	if owner != "" {
		q = "SELECT " + announcementFields + `,r.seen,r.acknowledged FROM ageui_announcements a JOIN ageui_receipts r ON r.cluster_id=a.cluster_id AND r.revision=a.revision
 WHERE a.cluster_id=$1 AND r.owner=$2 AND a.published AND NOT a.finished AND a.starts<=$3 AND a.ends>$3 ORDER BY a.starts DESC LIMIT 200`
		args = append(args, owner, now)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []announcement{}
	for rows.Next() {
		n, err := scanAnnouncement(rows)
		if err != nil {
			return nil, err
		}
		if owner != "" {
			n.Targets = nil
			n.Audience = ""
		}
		list = append(list, n)
	}
	return list, rows.Err()
}

func (s *jobShareStore) receipts(ctx context.Context, revision string) ([]receipt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT owner,seen,acknowledged FROM ageui_receipts WHERE cluster_id=$1 AND revision=$2 ORDER BY owner`, s.cluster, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []receipt{}
	for rows.Next() {
		var r receipt
		if err = rows.Scan(&r.Owner, &r.Seen, &r.Acknowledged); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (a *application) serveAnnouncements(w http.ResponseWriter, r *http.Request, owner string, admin bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	failure := func() { writeError(w, 503, "unavailable", "Объявления недоступны.") }
	if s == nil || s.ensureInbox(ctx) != nil {
		failure()
		return
	}
	now := time.Now().Unix()
	if r.Method == "GET" {
		var data any
		var err error
		if admin && r.URL.Query().Has("audience") {
			n := announcement{announcementContent: announcementContent{Audience: r.URL.Query().Get("audience"), Targets: r.URL.Query()["target"]}}
			var x clusterSnapshot
			if n.Audience == "queues" && a.jobs != nil {
				a.jobs.mu.RLock()
				x.Jobs, x.JobsAt, x.JobsStale = a.jobs.byOwner, a.jobs.updatedAt, a.jobs.stale
				a.jobs.mu.RUnlock()
			}
			roles := a.roles.Load()
			if !n.ready(roles, x) {
				failure()
				return
			}
			rows, e := s.db.QueryContext(ctx, "SELECT owner FROM ageui_inbox_preferences WHERE cluster_id=$1 ORDER BY owner", s.cluster)
			if e != nil {
				failure()
				return
			}
			defer rows.Close()
			names := []string{}
			for rows.Next() {
				var user string
				if rows.Scan(&user) != nil {
					failure()
					return
				}
				if n.matches(user, roles, x.Jobs[user]) {
					names = append(names, user)
				}
			}
			data, err = names, rows.Err()
		} else if admin && r.URL.Query().Has("revision") {
			data, err = s.receipts(ctx, r.URL.Query().Get("revision"))
		} else {
			if admin {
				owner = ""
			}
			data, err = s.announcements(ctx, owner, now)
		}
		if err != nil {
			failure()
			return
		}
		writeJSON(w, 200, data)
		return
	}
	var input struct {
		announcement
		Action string `json:"action"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	invalid := func() {
		writeError(w, 400, "invalid_announcement", "Проверьте параметры объявления.")
	}
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
		invalid()
		return
	}
	n := input.announcement
	var result sql.Result
	var err error
	switch {
	case admin && input.Action == "save":
		n.Reminder = false
		if !n.valid(now) || n.Email && a.mailer == nil || n.Audience == "queues" && !validAnnouncementQueues(n.Targets, a.queues) {
			invalid()
			return
		}
		if n.Level == "error" {
			n.Banner = true
			n.Require = true
		}
		raw, _ := json.Marshal(n.announcementContent)
		revision := rand.Text()
		if n.ID == "" {
			n.ID = rand.Text()
			result, err = s.db.ExecContext(ctx, `INSERT INTO ageui_announcements(cluster_id,id,revision,content,starts,ends,draft) VALUES($1,$2,$3,$4,$5,$6,$7)`, s.cluster, n.ID, revision, string(raw), n.Starts, n.Ends, n.Draft)
		} else {
			result, err = s.db.ExecContext(ctx, `UPDATE ageui_announcements SET revision=$1,content=$2,starts=$3,ends=$4,draft=$5,published=FALSE WHERE cluster_id=$6 AND id=$7 AND revision=$8 AND NOT finished`, revision, string(raw), n.Starts, n.Ends, n.Draft, s.cluster, n.ID, n.Revision)
		}
	case admin && input.Action == "finish":
		result, err = s.db.ExecContext(ctx, `UPDATE ageui_announcements SET finished=TRUE WHERE cluster_id=$1 AND id=$2 AND revision=$3 AND NOT finished`, s.cluster, n.ID, n.Revision)
	case admin && input.Action == "remind" && a.mailer != nil:
		result, err = s.db.ExecContext(ctx, `UPDATE ageui_receipts SET pending=TRUE WHERE cluster_id=$1 AND revision=$2 AND acknowledged=0 AND NOT pending AND EXISTS(SELECT 1 FROM ageui_announcements WHERE cluster_id=$1 AND revision=$2 AND id=$3 AND published AND NOT finished AND ends>$4)`, s.cluster, n.Revision, n.ID, now)
	case !admin && (input.Action == "read" || input.Action == "ack"):
		set := "seen=CASE WHEN seen=0 THEN $1 ELSE seen END"
		if input.Action == "ack" {
			set += ",acknowledged=CASE WHEN acknowledged=0 THEN $1 ELSE acknowledged END"
		}
		result, err = s.db.ExecContext(ctx, "UPDATE ageui_receipts SET "+set+` WHERE cluster_id=$2 AND revision=$3 AND owner=$4 AND EXISTS(SELECT 1 FROM ageui_announcements WHERE cluster_id=$2 AND revision=$3 AND published AND NOT finished AND starts<=$1 AND ends>$1)`, now, s.cluster, n.Revision, owner)
	default:
		invalid()
		return
	}
	if aw, ok := w.(*auditWriter); ok && err == nil {
		if count, _ := result.RowsAffected(); count > 0 {
			aw.entry.Object = n.ID
		}
		aw.entry.Action = "announcements." + input.Action
	}
	if err != nil {
		failure()
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		writeError(w, 409, "stale", "Обновите список объявлений.")
		return
	}
	writeJSON(w, 200, map[string]string{"id": n.ID})
}

// Commit membership and publication together so a new leader can resume delivery.
func (a *application) publishAnnouncements(ctx context.Context, x clusterSnapshot, now int64) error {
	s := a.shares
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	if err := s.publishMaintenanceReminders(ctx, now); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+announcementFields+`,0,0 FROM ageui_announcements a WHERE cluster_id=$1 AND NOT draft AND NOT finished AND starts<=$2 AND ends>$2 AND NOT published ORDER BY starts LIMIT 50`, s.cluster, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	var due []announcement
	for rows.Next() {
		n, err := scanAnnouncement(rows)
		if err != nil {
			return err
		}
		due = append(due, n)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, n := range due {
		if err = a.publishAnnouncement(ctx, x, n); err != nil {
			return err
		}
	}
	if a.mailer != nil {
		return s.queueAnnouncements(ctx, now)
	}
	return nil
}

func (n announcement) matches(owner string, roles *gridRoles, jobs []job) bool {
	switch n.Audience {
	case "all":
		return true
	case "roles":
		return slices.Contains(n.Targets, roles.role(owner))
	case "queues":
		for _, j := range jobs {
			if j.Queue != nil {
				queue, _, _ := strings.Cut(*j.Queue, "@")
				if slices.Contains(n.Targets, queue) {
					return true
				}
			}
		}
	}
	return false
}

func (n announcement) ready(roles *gridRoles, x clusterSnapshot) bool {
	switch n.Audience {
	case "roles":
		return roles != nil && roles.managers != nil && roles.operators != nil
	case "queues":
		return !x.JobsStale && !x.JobsAt.IsZero() && time.Since(x.JobsAt) <= 2*jobsRefreshInterval
	}
	return n.Audience == "all"
}

func (a *application) publishAnnouncement(ctx context.Context, x clusterSnapshot, n announcement) error {
	roles := a.roles.Load()
	if !n.ready(roles, x) {
		return nil
	}
	s := a.shares
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE ageui_announcements SET published=TRUE,everyone=$3 WHERE cluster_id=$1 AND revision=$2 AND NOT published AND NOT finished", s.cluster, n.Revision, n.Audience == "all")
	if err != nil {
		return err
	}
	if count, _ := res.RowsAffected(); count == 0 {
		return nil
	}
	q := `INSERT INTO ageui_receipts(cluster_id,revision,owner,pending) SELECT cluster_id,$2,owner,$3 FROM ageui_inbox_preferences WHERE cluster_id=$1`
	args := []any{s.cluster, n.Revision, n.Email}
	if n.Audience != "all" {
		names := []string{}
		rows, err := tx.QueryContext(ctx, "SELECT owner FROM ageui_inbox_preferences WHERE cluster_id=$1", s.cluster)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var owner string
			if err = rows.Scan(&owner); err != nil {
				return err
			}
			if n.matches(owner, roles, x.Jobs[owner]) {
				names = append(names, owner)
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		data, _ := json.Marshal(names)
		args = append(args, string(data))
		if s.postgres {
			q += " AND owner IN (SELECT jsonb_array_elements_text($4::jsonb))"
		} else {
			q += " AND owner IN (SELECT value FROM json_each($4))"
		}
	}
	if _, err = tx.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *jobShareStore) queueAnnouncements(ctx context.Context, now int64) error {
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT r.owner,r.revision,a.content,COALESCE(m.address,''),COALESCE(m.source,''),COALESCE(m.preferences,''),COALESCE(m.updated,0)
 FROM ageui_receipts r JOIN ageui_announcements a ON a.cluster_id=r.cluster_id AND a.revision=r.revision
 LEFT JOIN ageui_notification_preferences m ON m.cluster_id=r.cluster_id AND m.owner=r.owner
 WHERE r.cluster_id=$1 AND r.pending AND NOT a.finished AND a.ends>$2 LIMIT 200`, s.cluster, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		owner, revision, content, prefs string
		sub                             subscription
	}
	var batch []item
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.owner, &i.revision, &i.content, &i.sub.Address, &i.sub.Source, &i.prefs, &i.sub.updated); err != nil {
			return err
		}
		batch = append(batch, i)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, i := range batch {
		res, err := tx.ExecContext(ctx, `UPDATE ageui_receipts SET pending=FALSE WHERE cluster_id=$1 AND revision=$2 AND owner=$3 AND pending`, s.cluster, i.revision, i.owner)
		if err != nil {
			return err
		}
		if count, _ := res.RowsAffected(); count == 0 || !mailbox(i.sub.Address) || json.Unmarshal([]byte(i.prefs), &i.sub.jobNotifications) != nil || !i.sub.Announcements {
			continue
		}
		var n announcementContent
		if err = json.Unmarshal([]byte(i.content), &n); err != nil {
			return err
		}
		view := mailView{Language: i.sub.Language, Cluster: mailLabel(s.cluster), Owner: mailLabel(i.owner), Zone: "UTC", Cards: []mailCard{{Title: n.Title, Note: n.Body, Tone: n.Level}}}
		raw, _ := json.Marshal(view)
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_queue(cluster_id,id,owner,subscription,body,created,due,attempts,view_data)
 VALUES($1,$2,$3,$4,$5,$6,$6,0,$7)`, s.cluster, rand.Text(), i.owner, "announcement:"+i.revision+":"+i.sub.fingerprint(), view.plain(), now, string(raw))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *application) validAnnouncementMail(ctx context.Context, d delivery, now int64) (bool, error) {
	ac, err := a.noticeAccess(ctx, d.owner, true)
	if err != nil || !ac.can(notificationsOwn) {
		return false, err
	}
	var one int
	_, ticket, _ := strings.Cut(d.fingerprint, ":")
	revision, _, _ := strings.Cut(ticket, ":")
	err = a.shares.db.QueryRowContext(ctx, `SELECT 1 FROM ageui_announcements a
 JOIN ageui_receipts r ON r.cluster_id=a.cluster_id AND r.revision=a.revision
 WHERE a.cluster_id=$1 AND a.revision=$2 AND a.published AND NOT a.finished AND a.ends>$3 AND r.owner=$4 AND r.acknowledged=0`, a.shares.cluster, revision, now, d.owner).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
