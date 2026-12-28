package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type adminUser struct {
	Name       string     `json:"name"`
	Grid       string     `json:"grid"`
	Configured bool       `json:"configured"`
	Registered bool       `json:"registered"`
	Active     bool       `json:"active"`
	GrantedBy  string     `json:"grantedBy"`
	GrantedAt  *time.Time `json:"grantedAt"`
	Expires    *time.Time `json:"expires"`
	Revision   string     `json:"revision"`
}

func (a *application) listAdminUsers(ctx context.Context, query string) ([]adminUser, error) {
	s := a.shares
	grid := a.roles.Load()
	external := []string{}
	add := func(names map[string]bool) {
		for name, enabled := range names {
			if enabled {
				external = append(external, name)
			}
		}
	}
	add(a.adminUsers)
	if grid != nil {
		add(grid.managers)
		add(grid.operators)
	}
	names, err := json.Marshal(external)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH users(name) AS (
 SELECT owner FROM ageui_inbox_preferences WHERE cluster_id=$1
 UNION SELECT username FROM ageui_user_roles WHERE cluster_id=$1
 UNION SELECT jsonb_array_elements_text($2::jsonb))
 SELECT u.name, p.owner IS NOT NULL, r.username IS NOT NULL AND (r.expires_at IS NULL OR r.expires_at>now()),
 coalesce(r.granted_by,''),r.granted_at,r.expires_at,coalesce(r.xmin::text,'')
 FROM users u LEFT JOIN ageui_user_roles r ON r.cluster_id=$1 AND r.username=u.name AND r.role='administrator'
 LEFT JOIN ageui_inbox_preferences p ON p.cluster_id=$1 AND p.owner=u.name
 WHERE strpos(lower(u.name),lower($3))>0 ORDER BY (u.name=$3) DESC,u.name LIMIT 101`, s.cluster, string(names), query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []adminUser{}
	for rows.Next() {
		var u adminUser
		if err := rows.Scan(&u.Name, &u.Registered, &u.Active, &u.GrantedBy, &u.GrantedAt, &u.Expires, &u.Revision); err != nil {
			return nil, err
		}
		u.Grid = grid.role(u.Name)
		u.Configured = a.adminUsers[u.Name]
		users = append(users, u)
	}
	return users, rows.Err()
}

func (a *application) serveAdminUsers(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	failure := func() {
		writeError(w, 503, "unavailable", "Список пользователей недоступен.")
	}
	invalid := func() {
		writeError(w, 400, "invalid_user", "Проверьте параметры назначения.")
	}
	if s.ensureInbox(ctx) != nil {
		failure()
		return
	}
	if r.Method == "GET" {
		query := r.URL.Query().Get("q")
		if len(query) > 255 {
			invalid()
			return
		}
		users, err := a.listAdminUsers(ctx, query)
		if err != nil {
			failure()
			return
		}
		writeJSON(w, 200, map[string]any{"users": users[:min(100, len(users))], "more": len(users) > 100})
		return
	}
	var in struct{ Name, Action, Revision string }
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !oidcUsername.MatchString(in.Name) || (in.Action != "grant" && in.Action != "revoke") {
		invalid()
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Object = in.Name
		aw.entry.Action = "users." + in.Action
	}
	if a.adminUsers[in.Name] || in.Name == owner {
		writeError(w, 403, "protected_user", "Назначение защищено конфигурацией.")
		return
	}
	if !a.confirmPermission(w, r, owner, adminUsersManage) {
		return
	}
	// Match the exact row seen by the administrator. Never replace a live grant.
	stmt := `DELETE FROM ageui_user_roles WHERE cluster_id=$1 AND username=$2 AND role='administrator'
 AND xmin::text=$3 AND (expires_at IS NULL OR expires_at>now())`
	args := []any{s.cluster, in.Name, in.Revision}
	if in.Action == "grant" {
		args = []any{s.cluster, in.Name, owner}
		const registered = `EXISTS (SELECT 1 FROM ageui_inbox_preferences WHERE cluster_id=$1 AND owner=$2)`
		stmt = `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by)
 SELECT $1,$2,'administrator',$3 WHERE ` + registered + ` ON CONFLICT DO NOTHING`
		if in.Revision != "" {
			args = append(args, in.Revision)
			stmt = `UPDATE ageui_user_roles SET granted_by=$3,granted_at=now(),expires_at=NULL
 WHERE cluster_id=$1 AND username=$2 AND role='administrator' AND xmin::text=$4 AND expires_at<=now() AND ` + registered
		}
	}
	result, err := s.db.ExecContext(ctx, stmt, args...)
	if err != nil {
		failure()
		return
	}
	if count, err := result.RowsAffected(); err != nil {
		failure()
		return
	} else if count != 1 {
		writeError(w, 409, "stale", "Обновите список пользователей.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
