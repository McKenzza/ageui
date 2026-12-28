package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/lib/pq"
)

var customRolePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

func validCustomRole(role string) bool {
	return customRolePattern.MatchString(role) && matrixRoles[role] == 0 && role != "unknown"
}

func (s *jobShareStore) customRoleNames(ctx context.Context) ([]string, error) {
	var names pq.StringArray
	err := s.db.QueryRowContext(ctx, `SELECT ARRAY(SELECT role FROM ageui_custom_roles WHERE cluster_id=$1 ORDER BY role)`, s.cluster).Scan(&names)
	return names, err
}

type roleChange struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Revision string `json:"revision"`
}

type rolePreview struct {
	roleChange
	Changes map[permission]bool `json:"changes"`
}

// Recompute the same before/after decisions on the primary for preview and commit.
// The revision binds the confirmation to the account, role and effective access.
func (a *application) previewRole(ctx context.Context, tx *sql.Tx, name, role string) (rolePreview, error) {
	s := a.shares
	var members pq.StringArray
	var admin bool
	err := tx.QueryRowContext(ctx, `SELECT
 ARRAY(SELECT role FROM ageui_custom_members WHERE cluster_id=$1 AND username=$2 ORDER BY role),
 EXISTS(SELECT 1 FROM ageui_user_roles WHERE cluster_id=$1 AND username=$2 AND role='administrator'
 AND (expires_at IS NULL OR expires_at>now()))
 FROM ageui_custom_roles WHERE cluster_id=$1 AND role=$3 AND
 (EXISTS(SELECT 1 FROM ageui_inbox_preferences WHERE cluster_id=$1 AND owner=$2)
 OR EXISTS(SELECT 1 FROM ageui_custom_members WHERE cluster_id=$1 AND username=$2 AND role=$3))`, s.cluster, name, role).Scan(&members, &admin)
	if err != nil {
		return rolePreview{}, err
	}
	ac := a.sessionAccess(name)
	ac.rules, err = s.permissionRules(ctx, tx)
	if err != nil {
		return rolePreview{}, err
	}
	if admin || a.adminUsers[name] {
		ac.roles |= administratorMask
	}
	ac.customRoles = members
	after := ac
	result := rolePreview{roleChange: roleChange{Name: name, Role: role, Action: "assign"}, Changes: map[permission]bool{}}
	if i := slices.Index(members, role); i >= 0 {
		result.Action = "remove"
		after.customRoles = slices.Delete(slices.Clone(members), i, i+1)
	} else {
		after.customRoles = append(slices.Clone(members), role)
	}
	before := map[permission]bool{}
	for p := range builtinPermissions {
		before[p] = ac.can(p)
		if next := after.can(p); next != before[p] {
			result.Changes[p] = next
		}
	}
	data, err := json.Marshal([]any{result, before, members})
	if err != nil {
		return rolePreview{}, err
	}
	sum := sha256.Sum256(data)
	result.Revision = hex.EncodeToString(sum[:])
	return result, nil
}

func (a *application) serveAdminRoles(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	invalid := func() { writeError(w, 400, "invalid_role", "Проверьте роль и логин.") }
	failure := func() { writeError(w, 503, "unavailable", "Роли недоступны.") }
	stale := func() { writeError(w, 409, "stale", "Обновите список ролей.") }
	var in roleChange
	read := r.Method == http.MethodGet
	if read {
		in.Name = r.URL.Query().Get("name")
		in.Role = r.URL.Query().Get("role")
	} else {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || (in.Action != "create" && in.Action != "assign" && in.Action != "remove") {
			invalid()
			return
		}
		if !a.confirmPermission(w, r, owner, adminRolesManage) {
			return
		}
	}
	if !validCustomRole(in.Role) {
		invalid()
		return
	}
	if in.Action == "create" {
		if in.Name != "" || in.Revision != "" {
			invalid()
			return
		}
		if aw, ok := w.(*auditWriter); ok {
			aw.entry.Action = "roles.create"
			aw.entry.Object = in.Role
		}
		res, err := s.db.ExecContext(ctx, `INSERT INTO ageui_custom_roles(cluster_id,role) VALUES($1,$2) ON CONFLICT DO NOTHING`, s.cluster, in.Role)
		if err != nil {
			failure()
			return
		}
		if n, err := res.RowsAffected(); err != nil {
			failure()
			return
		} else if n == 0 {
			stale()
			return
		}
		w.WriteHeader(204)
		return
	}
	if in.Name == "" || len(in.Name) > 255 || !read && in.Revision == "" {
		invalid()
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Action = "roles." + in.Action
		aw.entry.Object = in.Name
		if in.Action == "assign" {
			aw.entry.After = in.Role
		} else {
			aw.entry.Before = in.Role
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: read})
	if err != nil {
		failure()
		return
	}
	defer tx.Rollback()
	result, err := a.previewRole(ctx, tx, in.Name, in.Role)
	if errors.Is(err, sql.ErrNoRows) {
		stale()
		return
	}
	if err != nil {
		failure()
		return
	}
	if read {
		writeJSON(w, 200, result)
		return
	}
	if in != result.roleChange {
		stale()
		return
	}
	stmt := `DELETE FROM ageui_custom_members WHERE cluster_id=$1 AND username=$2 AND role=$3`
	args := []any{s.cluster, in.Name, in.Role}
	if in.Action == "assign" {
		stmt = `INSERT INTO ageui_custom_members(cluster_id,username,role,granted_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`
		args = append(args, owner)
	}
	res, err := tx.ExecContext(ctx, stmt, args...)
	if err == nil {
		var count int64
		count, err = res.RowsAffected()
		if err == nil && count != 1 {
			stale()
			return
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		var conflict *pq.Error
		if errors.As(err, &conflict) && conflict.Code == "40001" {
			stale()
			return
		}
		failure()
		return
	}
	w.WriteHeader(204)
}
