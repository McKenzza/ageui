package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lib/pq"
)

const mappingsPath = "/api/admin/role-mappings"
const mappingSchema = `CREATE TABLE IF NOT EXISTS ageui_role_mappings (
 cluster_id TEXT NOT NULL, id BIGSERIAL PRIMARY KEY, source TEXT NOT NULL,
 external_name TEXT NOT NULL, roles TEXT[] NOT NULL, enabled BOOLEAN NOT NULL,
 UNIQUE(cluster_id,source,external_name))`

type roleMapping struct {
	ID      string         `json:"id"`
	Source  string         `json:"source"`
	Name    string         `json:"name"`
	Roles   pq.StringArray `json:"roles"`
	Enabled bool           `json:"enabled"`
}

func (s *jobShareStore) mappings(ctx context.Context, ids string) ([]roleMapping, error) {
	if s == nil || !s.postgres {
		return []roleMapping{}, nil
	}
	return s.queryMappings(ctx, s.db, ids)
}

func (s *jobShareStore) queryMappings(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, ids string) ([]roleMapping, error) {
	result := []roleMapping{}
	query := `SELECT id,source,external_name,roles,enabled FROM ageui_role_mappings WHERE cluster_id=$1`
	args := []any{s.cluster}
	if ids != "" {
		query += ` AND enabled AND id=ANY(string_to_array($2, ',')::bigint[])`
		args = append(args, ids)
	}
	rows, err := db.QueryContext(ctx, query+" ORDER BY source,external_name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m roleMapping
		if err := rows.Scan(&m.ID, &m.Source, &m.Name, &m.Roles, &m.Enabled); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

type memberships map[string][]string

func oidcMemberships(claims map[string]any, client string) memberships {
	result := memberships{}
	add := func(source string, raw any) {
		values, ok := raw.([]any)
		if !ok {
			return
		}
		var names []string
		for _, value := range values {
			name, ok := value.(string)
			if !ok {
				return
			}
			names = append(names, name)
		}
		result[source] = names
	}
	add("oidc.groups", claims["groups"])
	add("oidc.roles", claims["roles"])
	realm, _ := claims["realm_access"].(map[string]any)
	add("oidc.realm", realm["roles"])
	resources, _ := claims["resource_access"].(map[string]any)
	app, _ := resources[client].(map[string]any)
	add("oidc.client", app["roles"])
	return result
}

func (groups memberships) match(rules []roleMapping) string {
	var ids []string
	for _, rule := range rules {
		if rule.Enabled && slices.Contains(groups[rule.Source], rule.Name) {
			ids = append(ids, rule.ID)
		}
	}
	return strings.Join(ids, ",")
}

// Only IDs matched at login or refresh travel with the session. Replacing a rule rotates
// its ID, so stale membership cannot authorize an edited or re-enabled rule.
type mappingKey struct{}
type sessionMappings struct{ owner, ids string }

func (a *application) mappedRoles(ctx context.Context, owner string) ([]roleMapping, error) {
	m, _ := ctx.Value(mappingKey{}).(*sessionMappings)
	if m == nil || m.owner != owner || m.ids == "" {
		return nil, nil
	}
	return a.shares.mappings(ctx, m.ids)
}

func (m roleMapping) valid(custom []string) bool {
	switch m.Source {
	case "ldap.memberOf", "oidc.groups", "oidc.roles", "oidc.realm", "oidc.client":
	default:
		return false
	}
	if m.Name == "" || len(m.Name) > 512 || strings.TrimSpace(m.Name) != m.Name || strings.IndexFunc(m.Name, unicode.IsControl) >= 0 || len(m.Roles) == 0 || len(m.Roles) > 64 {
		return false
	}
	slices.Sort(m.Roles)
	for i, role := range m.Roles {
		if i > 0 && role == m.Roles[i-1] || role != "user" && role != administratorRole && !slices.Contains(custom, role) {
			return false
		}
	}
	return true
}

func (a *application) serveMappings(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s := a.shares
	failure := func() { writeError(w, 503, "unavailable", "Правила недоступны.") }
	invalid := func() { writeError(w, 400, "invalid_mapping", "Проверьте правило.") }
	if r.Method == http.MethodGet {
		rows, err := s.mappings(ctx, "")
		if err != nil {
			failure()
			return
		}
		writeJSON(w, 200, rows)
		return
	}
	var in struct {
		roleMapping
		Delete bool `json:"delete"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		invalid()
		return
	}
	if in.ID != "" {
		if id, err := strconv.ParseInt(in.ID, 10, 64); err != nil || id <= 0 {
			invalid()
			return
		}
	}
	custom, err := s.customRoleNames(ctx)
	if err != nil {
		failure()
		return
	}
	if !in.valid(custom) || in.Delete && in.ID == "" {
		invalid()
		return
	}
	if !a.confirmPermission(w, r, owner, adminRolesManage) {
		return
	}
	action := "create"
	var res sql.Result
	args := []any{s.cluster, in.Source, in.Name, in.Roles, in.Enabled}
	switch {
	case in.Delete:
		action = "delete"
		res, err = s.db.ExecContext(ctx, `DELETE FROM ageui_role_mappings WHERE cluster_id=$1 AND source=$2 AND external_name=$3 AND roles=$4 AND enabled=$5 AND id=$6`, append(args, in.ID)...)
	case in.ID != "":
		action = "update"
		res, err = s.db.ExecContext(ctx, `UPDATE ageui_role_mappings SET id=DEFAULT,source=$2,external_name=$3,roles=$4,enabled=$5 WHERE cluster_id=$1 AND id=$6`, append(args, in.ID)...)
	default:
		res, err = s.db.ExecContext(ctx, `INSERT INTO ageui_role_mappings(cluster_id,source,external_name,roles,enabled) VALUES($1,$2,$3,$4,$5)`, args...)
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Action = "mapping." + action
		aw.entry.Object = in.Source + " " + in.Name + " → " + strings.Join(in.Roles, ",") + " enabled=" + strconv.FormatBool(in.Enabled)
	}
	if e, ok := err.(*pq.Error); ok && e.Code == "23505" {
		writeError(w, 409, "duplicate", "Правило уже существует.")
		return
	}
	if err != nil {
		failure()
		return
	}
	if n, err := res.RowsAffected(); err != nil {
		failure()
		return
	} else if n != 1 {
		writeError(w, 409, "stale", "Обновите список правил.")
		return
	}
	w.WriteHeader(204)
}
