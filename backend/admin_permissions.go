package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"
)

var matrixRoles = map[string]roleMask{
	"user": userMask, "operator": operatorMask, "manager": managerMask, administratorRole: administratorMask,
}

func (a *application) servePermissionMatrix(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	failure := func() { writeError(w, 503, "unavailable", "Матрица разрешений недоступна.") }
	valid := func(v string) bool { return v == "default" || v == "allow" || v == "deny" }
	if r.Method == "GET" {
		if query := r.URL.Query(); query.Has("role") {
			role, p, value := query.Get("role"), permission(query.Get("permission")), query.Get("value")
			if !validCustomRole(role) || !configurable(p) || !valid(value) {
				writeError(w, 400, "invalid_rule", "Проверьте роль и разрешение.")
				return
			}
			impact, err := a.customRuleImpact(ctx, role, p, value)
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, 404, "unknown_role", "Роль не найдена.")
				return
			}
			if err != nil {
				failure()
				return
			}
			writeJSON(w, 200, impact)
			return
		}
		rules, err := s.readPermissions(ctx)
		if err != nil {
			failure()
			return
		}
		custom, err := s.customRoleNames(ctx)
		if err != nil {
			failure()
			return
		}
		rows := map[permission]map[string]string{}
		for p := range builtinPermissions {
			if !configurable(p) {
				continue
			}
			row := map[string]string{}
			for role, mask := range matrixRoles {
				value := "default"
				if rules[p].allow&mask != 0 {
					value = "allow"
				} else if rules[p].deny&mask != 0 {
					value = "deny"
				}
				row[role] = value
			}
			for _, role := range custom {
				row[role] = "default"
				if allowed, ok := rules[p].custom[role]; ok {
					if allowed {
						row[role] = "allow"
					} else {
						row[role] = "deny"
					}
				}
			}
			rows[p] = row
		}
		writeJSON(w, 200, rows)
		return
	}
	var in struct {
		Role            string
		Permission      permission
		Previous, Value string
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !configurable(in.Permission) || !valid(in.Previous) || !valid(in.Value) || in.Previous == in.Value {
		writeError(w, 400, "invalid_rule", "Проверьте роль и разрешение.")
		return
	}
	table := "ageui_role_permissions"
	if matrixRoles[in.Role] == 0 {
		roles, err := s.customRoleNames(ctx)
		if err != nil {
			failure()
			return
		}
		if !validCustomRole(in.Role) || !slices.Contains(roles, in.Role) {
			writeError(w, 400, "invalid_rule", "Неизвестная роль.")
			return
		}
		table = "ageui_custom_permissions"
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Object = in.Role + "." + string(in.Permission)
		aw.entry.Action = "permissions." + in.Previous + "." + in.Value
	}
	if !a.confirmPermission(w, r, owner, adminRolesManage) {
		return
	}
	// Compare and write the cell atomically, including concurrent first overrides.
	args := []any{s.cluster, in.Role, in.Permission}
	var stmt string
	switch {
	case in.Previous == "default":
		stmt = `INSERT INTO ` + table + `(cluster_id,role,permission,allowed) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`
		args = append(args, in.Value == "allow")
	case in.Value == "default":
		stmt = `DELETE FROM ` + table + ` WHERE cluster_id=$1 AND role=$2 AND permission=$3 AND allowed=$4`
		args = append(args, in.Previous == "allow")
	default:
		stmt = `UPDATE ` + table + ` SET allowed=$5 WHERE cluster_id=$1 AND role=$2 AND permission=$3 AND allowed=$4`
		args = append(args, in.Previous == "allow", in.Value == "allow")
	}
	result, err := s.db.ExecContext(ctx, stmt, args...)
	if err != nil {
		failure()
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		failure()
		return
	}
	if n == 0 {
		writeError(w, 409, "stale", "Обновите матрицу разрешений.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Compare effective permissions rather than counting everyone with the role.
// Membership and rules come from a single snapshot. Only totals leave the server.
type ruleImpact struct {
	Members  int                `json:"members"`
	Affected int                `json:"affected"`
	Gains    map[permission]int `json:"gains"`
	Losses   map[permission]int `json:"losses"`
}

func (a *application) customRuleImpact(ctx context.Context, role string, p permission, value string) (ruleImpact, error) {
	impact := ruleImpact{Gains: map[permission]int{}, Losses: map[permission]int{}}
	s := a.shares
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return impact, err
	}
	defer tx.Rollback()
	rules, err := s.permissionRules(ctx, tx)
	if err != nil {
		return impact, err
	}
	updated := maps.Clone(rules)
	rule := rules[p]
	rule.custom = maps.Clone(rule.custom)
	if value == "default" {
		delete(rule.custom, role)
	} else {
		if rule.custom == nil {
			rule.custom = map[string]bool{}
		}
		rule.custom[role] = value == "allow"
	}
	updated[p] = rule
	rows, err := tx.QueryContext(ctx, `SELECT m.username,
 ARRAY(SELECT role FROM ageui_custom_members WHERE cluster_id=$1 AND username=m.username),
 EXISTS(SELECT 1 FROM ageui_user_roles WHERE cluster_id=$1 AND username=m.username
 AND role='administrator' AND (expires_at IS NULL OR expires_at>now()))
 FROM ageui_custom_roles r LEFT JOIN ageui_custom_members m USING(cluster_id,role)
 WHERE r.cluster_id=$1 AND r.role=$2`, s.cluster, role)
	if err != nil {
		return impact, err
	}
	defer rows.Close()
	grid := a.roles.Load()
	for rows.Next() {
		var owner *string
		var roles pq.StringArray
		var admin bool
		if err := rows.Scan(&owner, &roles, &admin); err != nil {
			return impact, err
		}
		if owner == nil {
			return impact, nil
		}
		impact.Members++
		ac := a.gridAccess(*owner, grid.role(*owner))
		ac.rules, ac.customRoles = rules, roles
		if admin || a.adminUsers[*owner] {
			ac.roles |= administratorMask
		}
		after := ac
		after.rules = updated
		changed := false
		for key := range builtinPermissions {
			if granted := after.can(key); granted != ac.can(key) {
				changed = true
				if granted {
					impact.Gains[key]++
				} else {
					impact.Losses[key]++
				}
			}
		}
		if changed {
			impact.Affected++
		}
	}
	if err := rows.Err(); err != nil {
		return impact, err
	}
	if impact.Members == 0 {
		return impact, sql.ErrNoRows
	}
	return impact, nil
}
