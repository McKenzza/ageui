package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

var matrixRoles = map[string]roleMask{
	"user": userMask, "operator": operatorMask, "manager": managerMask, administratorRole: administratorMask,
}

func (a *application) servePermissionMatrix(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	failure := func() { writeError(w, 503, "unavailable", "Матрица разрешений недоступна.") }
	if r.Method == "GET" {
		rules, err := s.readPermissions(ctx)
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
	valid := func(v string) bool { return v == "default" || v == "allow" || v == "deny" }
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || matrixRoles[in.Role] == 0 || !configurable(in.Permission) || !valid(in.Previous) || !valid(in.Value) || in.Previous == in.Value {
		writeError(w, 400, "invalid_rule", "Проверьте роль и разрешение.")
		return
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
		stmt = `INSERT INTO ageui_role_permissions(cluster_id,role,permission,allowed) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`
		args = append(args, in.Value == "allow")
	case in.Value == "default":
		stmt = `DELETE FROM ageui_role_permissions WHERE cluster_id=$1 AND role=$2 AND permission=$3 AND allowed=$4`
		args = append(args, in.Previous == "allow")
	default:
		stmt = `UPDATE ageui_role_permissions SET allowed=$5 WHERE cluster_id=$1 AND role=$2 AND permission=$3 AND allowed=$4`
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
