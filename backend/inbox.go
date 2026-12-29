package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"
)

type inboxItem struct {
	Details   json.RawMessage `json:"details,omitempty"`
	ID        int64           `json:"id"`
	Category  string          `json:"category"`
	Severity  string          `json:"severity"`
	Kind      string          `json:"kind"`
	Job       int             `json:"job,omitempty"`
	Submitted int64           `json:"submitted,omitempty"`
	Created   int64           `json:"created"`
	Read      bool            `json:"read"`
}

type inboxPage struct {
	Items  []inboxItem `json:"items"`
	Unread int         `json:"unread"`
	Latest int64       `json:"latest"`
	Next   int64       `json:"next,omitempty"`
}

func (s *jobShareStore) ensureInbox(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inboxReady {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if s.postgres {
		// Serialize first-use DDL across replicas, including a simultaneous rollout.
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(174321, 901)"); err != nil {
			return err
		}
		id = "BIGSERIAL PRIMARY KEY"
	}
	schema := `CREATE TABLE IF NOT EXISTS ageui_inbox (
 id ` + id + `, cluster_id TEXT NOT NULL, owner TEXT NOT NULL, category TEXT NOT NULL,
 severity TEXT NOT NULL, kind TEXT NOT NULL, job_id BIGINT NOT NULL, submitted BIGINT NOT NULL,
 updated BIGINT, details TEXT, created BIGINT NOT NULL, is_read BOOLEAN NOT NULL DEFAULT FALSE)`
	for _, stmt := range []string{
		maintenanceSchema, maintenanceReminderSchema, drainSchema, jobWatchSchema, inboxGroupsSchema, incidentSchema, systemNoticeSchema, announcementSchema, receiptSchema,
		`CREATE INDEX IF NOT EXISTS ageui_receipts_pending ON ageui_receipts(cluster_id,revision) WHERE pending`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ageui_announcements_revision ON ageui_announcements(cluster_id,revision)`,
		`CREATE TABLE IF NOT EXISTS ageui_inbox_preferences(cluster_id TEXT NOT NULL, owner TEXT NOT NULL, preferences TEXT NOT NULL, updated BIGINT NOT NULL, PRIMARY KEY(cluster_id,owner))`,
		`CREATE TABLE IF NOT EXISTS ageui_inbox_checkpoint(cluster_id TEXT PRIMARY KEY, source TEXT NOT NULL, position BIGINT NOT NULL, boundary TEXT NOT NULL)`,
		schema,
	} {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT * FROM ageui_inbox WHERE 1=0")
	if err != nil {
		return err
	}
	columns, err := rows.Columns()
	rows.Close()
	if err != nil {
		return err
	}
	if !slices.Contains(columns, "details") {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE ageui_inbox ADD COLUMN details TEXT"); err != nil {
			return err
		}
	}
	if s.postgres && !slices.Contains(columns, "updated") {
		if _, err = tx.ExecContext(ctx, "ALTER TABLE ageui_inbox ADD COLUMN updated BIGINT"); err != nil {
			return err
		}
	}
	// A stale read request must never match a new notification after cleanup.
	// SQLite can only add AUTOINCREMENT by rebuilding the table.
	if !s.postgres && !slices.Contains(columns, "updated") {
		const fields = "id,cluster_id,owner,category,severity,kind,job_id,submitted,details,created,is_read"
		for _, stmt := range []string{
			"ALTER TABLE ageui_inbox RENAME TO ageui_inbox_legacy",
			schema,
			"INSERT INTO ageui_inbox (" + fields + ") SELECT " + fields + " FROM ageui_inbox_legacy",
			"DROP TABLE ageui_inbox_legacy",
		} {
			if _, err = tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS ageui_inbox_owner ON ageui_inbox(cluster_id,owner,id DESC)`,
		`CREATE INDEX IF NOT EXISTS ageui_inbox_unread ON ageui_inbox(cluster_id,owner,id DESC) WHERE NOT is_read`,
	} {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.inboxReady = true
	return nil
}

func (s *jobShareStore) addInbox(ctx context.Context, owner string, item inboxItem) error {
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	err := s.insertInbox(ctx, s.db, owner, item, time.Now().Unix())
	if m := s.notificationMetrics(); m != nil && err == nil {
		m.created.Inc()
	}
	return err
}

func (s *jobShareStore) insertInbox(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, owner string, item inboxItem, created int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO ageui_inbox(cluster_id,owner,category,severity,kind,job_id,submitted,created,details)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''))`, s.cluster, owner, item.Category, item.Severity, item.Kind, item.Job, item.Submitted, created, string(item.Details))
	return err
}

// A failed notification must never cause a completed command to be retried.
func (a *application) notifyInbox(parent context.Context, owner string, item inboxItem) {
	if a.shares == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), time.Second)
	defer cancel()
	if item.Category == "jobs" {
		n, err := a.shares.inboxPreferences(ctx, owner)
		if err != nil || !n.Actions {
			return
		}
	}
	if err := a.shares.addInbox(ctx, owner, item); err != nil {
		a.shares.notificationMetrics().fail("write")
		slog.Warn("inbox_write_failed", "kind", item.Kind)
	}
}

const inboxLimit = 25

// The API derives role from the authenticated session on every request.
func inboxVisibility(ac access) string {
	var filter string
	if !ac.can(notificationsData) {
		filter += " AND category <> 'data'"
	}
	if !ac.can(notificationsInfrastructure) {
		filter += " AND category <> 'admin'"
	}
	if !ac.can(notificationsCertificates) {
		filter += " AND category <> 'manager'"
	}
	return filter
}

func (s *jobShareStore) visibleInbox(ctx context.Context, owner, category, severity, state string, before int64, countOnly bool, ac access) (inboxPage, error) {
	visibility := inboxVisibility(ac)
	var p inboxPage
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(id),0) FROM ageui_inbox WHERE cluster_id=$1 AND owner=$2 AND NOT is_read`+visibility, s.cluster, owner).Scan(&p.Unread, &p.Latest)
	if err != nil || countOnly {
		return p, err
	}
	query := `SELECT id,category,severity,kind,job_id,submitted,created,is_read,details FROM ageui_inbox WHERE cluster_id=$1 AND owner=$2` + visibility
	args := []any{s.cluster, owner}
	if before > 0 {
		args = append(args, before)
		query += " AND id<$3"
	}
	for _, f := range []struct{ column, value string }{{"category", category}, {"severity", severity}} {
		if f.value != "" {
			args = append(args, f.value)
			query += " AND " + f.column + "=$" + strconv.Itoa(len(args))
		}
	}
	if state == "read" {
		query += " AND is_read"
	} else if state == "unread" {
		query += " AND NOT is_read"
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY id DESC LIMIT "+strconv.Itoa(inboxLimit+1), args...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Items = []inboxItem{}
	for rows.Next() {
		if len(p.Items) == inboxLimit {
			p.Next = p.Items[inboxLimit-1].ID
			break
		}
		var i inboxItem
		var details sql.NullString
		if err = rows.Scan(&i.ID, &i.Category, &i.Severity, &i.Kind, &i.Job, &i.Submitted, &i.Created, &i.Read, &details); err != nil {
			return p, err
		}
		if details.Valid {
			i.Details = json.RawMessage(details.String)
		}
		p.Items = append(p.Items, i)
	}
	return p, rows.Err()
}

func (a *application) serveInbox(w http.ResponseWriter, r *http.Request, owner string) {
	s := a.shares
	if s == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.ensureInbox(ctx); err != nil {
		s.notificationMetrics().fail("api")
		haUnavailable(w)
		return
	}
	ac, err := a.noticeAccess(ctx, owner, false)
	if !permissionResult(w, ac.can(notificationsOwn), err) {
		return
	}
	invalid := func() { writeError(w, 400, "invalid_notification", "Некорректный запрос.") }
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.ParseForm() != nil || len(r.PostForm) != 1 {
			invalid()
			return
		}
		key, op := "id", "="
		if r.PostForm.Has("through") {
			key, op = "through", "<="
		}
		id, err := strconv.ParseInt(r.PostForm.Get(key), 10, 64)
		if err != nil || id <= 0 || len(r.PostForm[key]) != 1 {
			invalid()
			return
		}
		result, err := s.db.ExecContext(ctx, "UPDATE ageui_inbox SET is_read=TRUE WHERE cluster_id=$1 AND owner=$2 AND NOT is_read AND id"+op+"$3"+inboxVisibility(ac), s.cluster, owner, id)
		if err != nil {
			s.notificationMetrics().fail("api")
			haUnavailable(w)
			return
		}
		if m := s.notificationMetrics(); m != nil {
			if n, err := result.RowsAffected(); err == nil {
				m.read.Add(float64(n))
			}
		}
		w.WriteHeader(204)
		return
	}
	q := r.URL.Query()
	before, err := strconv.ParseInt(q.Get("before"), 10, 64)
	state, category, severity := q.Get("state"), q.Get("category"), q.Get("severity")
	if (q.Has("before") && (err != nil || before <= 0)) ||
		!slices.Contains([]string{"", "read", "unread"}, state) ||
		!slices.Contains([]string{"", "jobs", "sessions", "node", "queue", "data", "admin", "manager"}, category) ||
		!slices.Contains([]string{"", "info", "error", "warning", "recovery"}, severity) {
		invalid()
		return
	}
	p, err := s.visibleInbox(ctx, owner, category, severity, state, before, q.Get("count") == "1", ac)
	if err != nil {
		s.notificationMetrics().fail("api")
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, p)
}
