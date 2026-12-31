package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ageui/internal/logging"
)

type auditEntry struct {
	Time      int64  `json:"time"`
	User      string `json:"user"`
	IP        string `json:"ip"`
	Method    string `json:"method"`
	Role      string `json:"role"`
	Action    string `json:"action"`
	Object    string `json:"object"`
	Result    string `json:"result"`
	Reason    string `json:"reason"`
	Before    string `json:"before"`
	After     string `json:"after"`
	RequestID string `json:"requestId"`
}

type auditWriter struct {
	http.ResponseWriter
	entry auditEntry
}

func (w *auditWriter) WriteHeader(status int) {
	if w.entry.Result == "" {
		switch {
		case status >= 500:
			w.entry.Result = "failed"
		case status >= 400:
			w.entry.Result = "denied"
		default:
			w.entry.Result = "success"
		}
		if w.entry.Reason == "" {
			w.entry.Reason = strconv.Itoa(status)
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditWriter) Write(data []byte) (int, error) {
	if w.entry.Result == "" {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(data)
}

func (a *application) startAudit(w http.ResponseWriter, r *http.Request, owner, token, jobID string) *auditWriter {
	e := auditEntry{Time: time.Now().Unix(), User: owner, Role: a.roles.Load().role(owner), RequestID: w.Header().Get(logging.RequestIDHeader)}
	if e.RequestID == "" {
		e.RequestID = rand.Text()
	}
	if ip := clientIP(r, a.logins.config.proxies); ip.IsValid() {
		e.IP = ip.String()
	}
	if owner != "" {
		if strings.HasPrefix(token, "oidc.") {
			e.Method = "oidc"
		} else if strings.HasPrefix(token, "ldap.") {
			e.Method = "ldap"
		}
	}
	switch r.URL.Path {
	case "/api/admin/sessions":
		e.Action = "sessions"
	case mappingsPath:
		e.Action = "mapping"
	case "/api/admin/roles":
		e.Action = "roles"
	case "/api/admin/permissions":
		e.Action = "permissions"
	case "/api/admin/users", blockPath:
		e.Action = "users"
	case maintenancePath:
		e.Action = "maintenance"
	case "/api/admin/announcements":
		e.Action = "announcements"
	case adminPreviewPath:
		e.Action = "check-node.preview"
	case adminConfirmPath:
		e.Action = "check-node.confirm"
	default:
		e.Action = "job"
		if id, err := strconv.Atoi(jobID); err == nil && id > 0 {
			e.Object = strconv.Itoa(id)
		}
	}
	return &auditWriter{w, e}
}

func (s *jobShareStore) initAudit(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	id := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if s.postgres {
		id = "BIGSERIAL PRIMARY KEY"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.postgres {
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926042, 2)"); err != nil {
			return err
		}
	}
	for _, stmt := range []string{batchSchema, batchIndex,
		`CREATE TABLE IF NOT EXISTS ageui_audit(id ` + id + `,cluster_id TEXT NOT NULL,at_sec BIGINT NOT NULL,
 username TEXT NOT NULL,ip TEXT NOT NULL,method TEXT NOT NULL,grid_role TEXT NOT NULL,action TEXT NOT NULL,
 target TEXT NOT NULL,result TEXT NOT NULL,reason TEXT NOT NULL,prior TEXT NOT NULL,subsequent TEXT NOT NULL,request_id TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ageui_audit_page ON ageui_audit(cluster_id,id)`,
		`CREATE INDEX IF NOT EXISTS ageui_audit_expiry ON ageui_audit(cluster_id,at_sec)`,
	} {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// A disconnected client must not erase the outcome of an already issued command.
func (s *jobShareStore) recordAudit(parent context.Context, w *auditWriter) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	e := w.entry
	if e.Result == "" {
		e.Result = "failed"
		e.Reason = "interrupted"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ageui_audit(cluster_id,at_sec,username,ip,method,grid_role,action,target,result,reason,prior,subsequent,request_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, s.cluster, e.Time, e.User, e.IP, e.Method, e.Role, e.Action, e.Object, e.Result, e.Reason, e.Before, e.After, e.RequestID)
	if err != nil {
		slog.Error("audit_write_failed", "request_id", e.RequestID)
	}
}

func auditCutoff(days int) int64 { return time.Now().Unix() - int64(days)*86400 }

func (s *jobShareStore) expireAudit(ctx context.Context, days int) (int64, error) {
	if _, err := workerExec(ctx, s.db, `DELETE FROM ageui_batch WHERE cluster_id=$1 AND id IN (SELECT id FROM ageui_batch WHERE cluster_id=$1 AND started<$2 LIMIT 1000)`, s.cluster, auditCutoff(days)); err != nil {
		return 0, err
	}
	res, err := workerExec(ctx, s.db, `DELETE FROM ageui_audit WHERE id IN (SELECT id FROM ageui_audit WHERE cluster_id=$1 AND at_sec<$2 ORDER BY at_sec LIMIT 1000)`, s.cluster, auditCutoff(days))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *jobShareStore) cleanupAudit(ctx context.Context, days int) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		run, cancel := context.WithTimeout(ctx, 5*time.Second)
		n, err := s.expireAudit(run, days)
		cancel()
		delay := time.Hour
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("audit_cleanup_failed")
			}
		} else if n == 1000 {
			delay = time.Second
		}
		timer.Reset(delay)
	}
}

type auditPage struct {
	Entries []auditEntry `json:"entries"`
	Next    string       `json:"next,omitempty"`
}

func (s *jobShareStore) auditQuery(q url.Values, days int) (string, []any, bool) {
	stmt := `SELECT id,at_sec,username,ip,method,grid_role,action,target,result,reason,prior,subsequent,request_id FROM ageui_audit WHERE cluster_id=$1 AND at_sec>=$2`
	args := []any{s.cluster, auditCutoff(days)}
	clauses := map[string]string{"user": "username=", "object": "target=", "action": "action=", "result": "result=", "from": "at_sec>=", "to": "at_sec<", "cursor": "id<"}
	for key, vs := range q {
		if len(vs) != 1 || !utf8.ValidString(vs[0]) || len(vs[0]) > 255 || strings.ContainsRune(vs[0], 0) {
			return "", nil, false
		}
		if key == "objectType" {
			if vs[0] != "user" {
				return "", nil, false
			}
			// A role, job or node can have the same identifier as a login.
			stmt += ` AND target<>'' AND action IN (
 'users.grant','users.extend','users.revoke','users.block','users.unblock',
 'roles.assign','roles.remove','sessions.end','sessions.others','sessions.all',
 'add-manager.preview','add-manager.confirm','remove-manager.preview','remove-manager.confirm',
 'add-operator.preview','add-operator.confirm','remove-operator.preview','remove-operator.confirm')`
			continue
		}
		var value any = vs[0]
		clause := clauses[key]
		if clause == "" {
			return "", nil, false
		}
		if key == "from" || key == "to" || key == "cursor" {
			v, err := strconv.ParseInt(vs[0], 10, 64)
			if err != nil || v < 0 {
				return "", nil, false
			}
			value = v
		}
		args = append(args, value)
		stmt += fmt.Sprintf(" AND %s$%d", clause, len(args))
	}
	return stmt + " ORDER BY id DESC LIMIT 51", args, true
}

func readAudit(rows *sql.Rows) (auditPage, error) {
	defer rows.Close()
	page := auditPage{Entries: []auditEntry{}}
	var id int64
	for rows.Next() {
		if len(page.Entries) == 50 {
			page.Next = strconv.FormatInt(id, 10)
			break
		}
		var e auditEntry
		if err := rows.Scan(&id, &e.Time, &e.User, &e.IP, &e.Method, &e.Role, &e.Action, &e.Object, &e.Result, &e.Reason, &e.Before, &e.After, &e.RequestID); err != nil {
			return page, err
		}
		page.Entries = append(page.Entries, e)
	}
	return page, rows.Err()
}

func (a *application) serveAudit(w http.ResponseWriter, r *http.Request) {
	unavailable := func() { writeError(w, 503, "audit_unavailable", "Журнал аудита недоступен.") }
	if a.shares == nil {
		unavailable()
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	stmt, args, valid := a.shares.auditQuery(q, a.auditDays)
	if err != nil || !valid {
		writeError(w, 400, "invalid_filter", "Некорректный фильтр.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	rows, err := a.shares.db.QueryContext(ctx, stmt, args...)
	if err != nil {
		unavailable()
		return
	}
	page, err := readAudit(rows)
	if err != nil {
		unavailable()
		return
	}
	writeJSON(w, 200, page)
}
