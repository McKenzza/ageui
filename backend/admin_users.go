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
	"strings"
	"time"

	"github.com/lib/pq"
)

const userActivityPath = "/api/admin/users/activity"

type userActivity struct {
	Name      string         `json:"name"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Stale     bool           `json:"stale"`
	Counts    map[string]int `json:"counts"`
	Slots     int64          `json:"slots"`
	Queues    []string       `json:"queues"`
	Nodes     []string       `json:"nodes"`
}

func (a *application) serveUserActivity(w http.ResponseWriter, r *http.Request, owner string) {
	names := r.URL.Query()["name"]
	if len(names) != 1 || names[0] == "" || len(names[0]) > 255 {
		writeError(w, 400, "invalid_user", "Укажите логин пользователя.")
		return
	}
	name := names[0]
	required := jobsReadOwn
	if name != owner {
		required = jobsReadAll
	}
	if !a.requirePermission(w, r, owner, required) {
		return
	}
	var rows []job
	result := userActivity{Name: name, Counts: map[string]int{}}
	if a.jobs != nil {
		rows, result.Stale, result.UpdatedAt, _ = a.jobs.forOwner(name)
	}
	if result.UpdatedAt.IsZero() {
		writeError(w, 503, "jobs_unavailable", "Список задач недоступен.")
		return
	}
	queues, nodes := map[string]bool{}, map[string]bool{}
	for _, j := range rows {
		// Match the Jobs table, including grouped array ranges as one row.
		result.Counts[j.Status]++
		if j.Status != "running" && j.Status != "suspended" {
			continue
		}
		if j.Slots > 0 {
			result.Slots += int64(j.Slots)
		}
		if j.Queue != nil {
			queues[*j.Queue] = true
		}
		if j.Node != nil {
			nodes[*j.Node] = true
		}
	}
	result.Queues = slices.AppendSeq([]string{}, maps.Keys(queues))
	slices.Sort(result.Queues)
	result.Nodes = slices.AppendSeq([]string{}, maps.Keys(nodes))
	slices.Sort(result.Nodes)
	writeJSON(w, 200, result)
}

type signInEvent struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
}

type customGrant struct {
	Role      string    `json:"role"`
	GrantedBy string    `json:"grantedBy"`
	GrantedAt time.Time `json:"grantedAt"`
}

type adminUser struct {
	CustomGrants  []customGrant  `json:"customGrants,omitempty"`
	SignIns       []signInEvent  `json:"signIns,omitempty"`
	Blocked       bool           `json:"blocked"`
	BlockedUntil  *time.Time     `json:"blockedUntil,omitempty"`
	BlockRevision string         `json:"blockRevision"`
	MappedRoles   []roleMapping  `json:"mappedRoles,omitempty"`
	GridManager   bool           `json:"gridManager"`
	GridOperator  bool           `json:"gridOperator"`
	CustomRoles   pq.StringArray `json:"customRoles"`
	Name          string         `json:"name"`
	Grid          string         `json:"grid"`
	Configured    bool           `json:"configured"`
	Registered    bool           `json:"registered"`
	Active        bool           `json:"active"`
	GrantedBy     string         `json:"grantedBy"`
	GrantedAt     *time.Time     `json:"grantedAt"`
	Expires       *time.Time     `json:"expires"`
	Revision      string         `json:"revision"`
}

func (a *application) listAdminUsers(ctx context.Context, query string) ([]adminUser, error) {
	return a.filteredAdminUsers(ctx, query, "", "")
}

func (a *application) filteredAdminUsers(ctx context.Context, query, state, role string) ([]adminUser, error) {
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
	// A login can precede the first profile request that registers inbox preferences.
	sessionUsers := ""
	matches := map[string]string{}
	if a.ha != nil {
		sessionUsers = ` UNION SELECT username FROM ageui_ha_session WHERE cluster=$1 AND expires>now()`
	} else {
		now := time.Now()
		active := map[string]bool{}
		a.sessions.entries.Range(func(_, value any) bool {
			entry := value.(session)
			if now.Before(entry.expiresAt) {
				active[entry.username] = true
				if entry.mappingIDs != "" {
					matches[entry.username] += entry.mappingIDs + ","
				}
			}
			return true
		})
		add(active)
	}
	// Apply membership before the result limit. A manager may also be an operator.
	var members pq.StringArray
	if role != "" {
		if grid == nil || role != "operator" && grid.managers == nil || role != "manager" && grid.operators == nil {
			return nil, errors.New("Grid Engine membership unavailable")
		}
		members = pq.StringArray{}
		for name, enabled := range grid.managers {
			if enabled && role != "operator" {
				members = append(members, name)
			}
		}
		for name, enabled := range grid.operators {
			if enabled && role != "manager" {
				members = append(members, name)
			}
		}
	}
	names, err := json.Marshal(external)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH users(name) AS (
 SELECT owner FROM ageui_inbox_preferences WHERE cluster_id=$1
 UNION SELECT username FROM ageui_login_history WHERE cluster_id=$1
 UNION SELECT username FROM ageui_account_blocks WHERE cluster_id=$1
 UNION SELECT username FROM ageui_user_roles WHERE cluster_id=$1
 UNION SELECT username FROM ageui_custom_members WHERE cluster_id=$1
 UNION SELECT jsonb_array_elements_text($2::jsonb)`+sessionUsers+`)
 SELECT u.name,coalesce(b.generation,0),coalesce(b.blocked AND (b.until_at IS NULL OR b.until_at>now()),false),
 CASE WHEN b.blocked AND b.until_at>now() THEN b.until_at END, p.owner IS NOT NULL, r.username IS NOT NULL AND (r.expires_at IS NULL OR r.expires_at>now()),
 coalesce(r.granted_by,''),r.granted_at,r.expires_at,coalesce(r.xmin::text,''),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('role',role,'grantedBy',granted_by,'grantedAt',granted_at) ORDER BY role)
 FROM ageui_custom_members WHERE cluster_id=$1 AND username=u.name),'[]'::jsonb), COALESCE(h.entries,'[]'::jsonb)
 FROM users u LEFT JOIN ageui_user_roles r ON r.cluster_id=$1 AND r.username=u.name AND r.role='administrator'
 LEFT JOIN ageui_login_history h ON h.cluster_id=$1 AND h.username=u.name
 LEFT JOIN ageui_account_blocks b ON b.cluster_id=$1 AND b.username=u.name
 LEFT JOIN ageui_inbox_preferences p ON p.cluster_id=$1 AND p.owner=u.name
 WHERE strpos(lower(u.name),lower($3))>0
 AND ($4='' OR coalesce(b.blocked AND (b.until_at IS NULL OR b.until_at>now()),false)=($4='blocked'))
 AND ($5='' OR (u.name=ANY($6::text[]))=($5<>'user'))
 ORDER BY (u.name=$3) DESC,u.name LIMIT 101`, s.cluster, string(names), query, state, role, members)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []adminUser{}
	for rows.Next() {
		var u adminUser
		var history, grants []byte
		if err := rows.Scan(&u.Name, &u.BlockRevision, &u.Blocked, &u.BlockedUntil, &u.Registered, &u.Active, &u.GrantedBy, &u.GrantedAt, &u.Expires, &u.Revision, &grants, &history); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(history, &u.SignIns); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(grants, &u.CustomGrants); err != nil {
			return nil, err
		}
		u.CustomRoles = make(pq.StringArray, 0, len(u.CustomGrants))
		for _, grant := range u.CustomGrants {
			u.CustomRoles = append(u.CustomRoles, grant.Role)
		}
		u.Grid = grid.role(u.Name)
		if grid != nil {
			u.GridManager = grid.managers[u.Name]
			u.GridOperator = grid.operators[u.Name]
		}
		u.Configured = a.adminUsers[u.Name]
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if a.ha != nil && len(users) > 0 {
		var names pq.StringArray
		for _, u := range users {
			names = append(names, u.Name)
		}
		sessions, err := s.db.QueryContext(ctx, `SELECT username,mapping_ids FROM ageui_ha_session WHERE cluster=$1 AND username=ANY($2) AND expires>now() AND mapping_ids IS NOT NULL`, a.ha.cluster, names)
		if err != nil {
			return nil, err
		}
		defer sessions.Close()
		for sessions.Next() {
			var name, ids string
			if err := sessions.Scan(&name, &ids); err != nil {
				return nil, err
			}
			matches[name] += ids + ","
		}
		if err := sessions.Err(); err != nil {
			return nil, err
		}
	}
	if len(matches) > 0 {
		rules, err := s.mappings(ctx, "")
		if err != nil {
			return nil, err
		}
		for i, u := range users {
			ids := "," + matches[u.Name]
			for _, rule := range rules {
				if rule.Enabled && strings.Contains(ids, ","+rule.ID+",") {
					users[i].MappedRoles = append(users[i].MappedRoles, rule)
				}
			}
		}
	}
	return users, nil
}

type userPermissions struct {
	Name        string                `json:"name"`
	Revision    string                `json:"revision"`
	Active      bool                  `json:"active"`
	Configured  bool                  `json:"configured"`
	Grid        string                `json:"grid"`
	Permissions map[permission]bool   `json:"permissions"`
	Reasons     map[permission]string `json:"reasons"`
	Changes     map[permission]bool   `json:"changes"`
}

func (a *application) describeUser(u adminUser) (userPermissions, error) {
	ac := a.gridAccess(u.Name, u.Grid)
	ac.customRoles = u.CustomRoles
	if u.Active || u.Configured {
		ac.roles |= administratorMask
	}
	if a.permissions != nil {
		rules, err := a.permissions.snapshot()
		if err != nil {
			return userPermissions{}, err
		}
		ac.rules = rules
	}
	after := ac
	if !u.Configured && (u.Registered || u.Active) {
		after.roles ^= administratorMask
	}
	result := userPermissions{Name: u.Name, Revision: u.Revision, Active: u.Active, Configured: u.Configured, Grid: u.Grid,
		Permissions: map[permission]bool{}, Reasons: map[permission]string{}, Changes: map[permission]bool{}}
	for p := range builtinPermissions {
		allowed, reason := ac.decision(p)
		result.Permissions[p] = allowed
		result.Reasons[p] = reason
		if next := after.can(p); next != allowed {
			result.Changes[p] = next
		}
	}
	return result, nil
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
		detail := r.URL.Query().Has("permissions")
		if detail {
			query = r.URL.Query().Get("permissions")
			if query == "" {
				invalid()
				return
			}
		}
		state, role := r.URL.Query().Get("state"), r.URL.Query().Get("gridRole")
		if len(query) > 255 || detail && (state != "" || role != "") ||
			state != "" && state != "blocked" && state != "unblocked" ||
			role != "" && role != "manager" && role != "operator" && role != "user" {
			invalid()
			return
		}
		users, err := a.filteredAdminUsers(ctx, query, state, role)
		if err != nil {
			failure()
			return
		}
		if detail {
			// Exact matches sort first. Never return another account for a partial login.
			if len(users) == 0 || users[0].Name != query {
				writeError(w, 404, "unknown_user", "Пользователь не найден.")
				return
			}
			result, err := a.describeUser(users[0])
			if err != nil {
				failure()
				return
			}
			writeJSON(w, 200, result)
			return
		}
		roles, err := s.customRoleNames(ctx)
		if err != nil {
			failure()
			return
		}
		writeJSON(w, 200, map[string]any{"gridRoleActions": a.gridRoleEnabled(owner) && a.roles.Load().role(owner) == "manager", "customRoles": roles, "users": users[:min(100, len(users))], "more": len(users) > 100})
		return
	}
	var in struct {
		Name, Action, Revision string
		Term                   json.RawMessage
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !oidcUsername.MatchString(in.Name) || (in.Action != "grant" && in.Action != "extend" && in.Action != "revoke") {
		invalid()
		return
	}
	// Omitted term preserves permanent grants by older clients. An explicit
	// but invalid term must never silently become permanent.
	var term string
	if len(in.Term) > 0 && (json.Unmarshal(in.Term, &term) != nil || term == "" || in.Action == "revoke") {
		invalid()
		return
	}
	var hours int
	var until *time.Time
	switch term {
	case "":
		if in.Action == "extend" {
			invalid()
			return
		}
	case "1h":
		hours = 1
	case "1d":
		hours = 24
	case "7d":
		hours = 168
	case "30d":
		hours = 720
	default:
		end, err := time.Parse(time.RFC3339, term)
		if err != nil || !end.After(time.Now()) || end.UTC().Year() > 9999 {
			invalid()
			return
		}
		until = &end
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
	if in.Action == "extend" {
		stmt = `UPDATE ageui_user_roles SET expires_at=coalesce($4::timestamptz,expires_at+$5::int*interval '1 hour')
 WHERE cluster_id=$1 AND username=$2 AND role='administrator' AND xmin::text=$3
 AND expires_at>now() AND ($4::timestamptz IS NULL OR $4>expires_at)`
		args = append(args, until, hours)
	} else if in.Action == "grant" {
		args = []any{s.cluster, in.Name, owner, until, hours}
		const registered = `EXISTS (SELECT 1 FROM ageui_inbox_preferences WHERE cluster_id=$1 AND owner=$2)`
		const expiry = `coalesce($4::timestamptz,now()+nullif($5::int,0)*interval '1 hour')`
		const valid = ` AND ($4::timestamptz IS NULL OR $4>now())`
		stmt = `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by,expires_at)
 SELECT $1,$2,'administrator',$3,` + expiry + ` WHERE ` + registered + valid + ` ON CONFLICT DO NOTHING`
		if in.Revision != "" {
			args = append(args, in.Revision)
			stmt = `UPDATE ageui_user_roles SET granted_by=$3,granted_at=now(),expires_at=` + expiry + `
 WHERE cluster_id=$1 AND username=$2 AND role='administrator' AND xmin::text=$6 AND expires_at<=now() AND ` + registered + valid
		}
	}
	var expires *time.Time
	err := s.db.QueryRowContext(ctx, stmt+" RETURNING expires_at", args...).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, 409, "stale", "Обновите список пользователей.")
		return
	}
	if err != nil {
		failure()
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		value := "permanent"
		if expires != nil {
			value = expires.UTC().Format(time.RFC3339Nano)
		}
		if in.Action == "revoke" {
			aw.entry.Before = value
		} else {
			aw.entry.After = value
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// userUsage counts accounting records, including retries, by completion time.
func (a *historyArchive) userUsage(ctx context.Context, owner string, f historyFilters) (intervalUsage, error) {
	return runHistoryReport(ctx, a, func(ctx context.Context, tx *sql.Tx) (intervalUsage, error) {
		var u intervalUsage
		if a.postgres && f.canRollup() {
			ready, err := a.rollupsReady(ctx, tx, f, -1)
			if err != nil {
				return u, err
			}
			if ready {
				err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(executions),0),SUM(runtime_seconds),SUM(cpu_seconds),SUM(slot_seconds),MAX(peak_vmem)
 FROM ageui_history_rollup WHERE cluster=$1 AND owner_name=$2 AND grain=$3 AND started>=$4 AND started<$5`,
					a.cluster, owner, rollupGrain(f, true, false, time.UTC), f.from, f.until).Scan(&u.executions, &u.runtime, &u.cpu, &u.slots, &u.peak)
				return u, err
			}
		}
		err := a.scanExecutions(ctx, tx, owner, f, func(_ int64, job historyJob, line string) error {
			u.observeExecution(job, strings.SplitN(line, ":", 44))
			return nil
		})
		return u, err
	})
}

func (a *application) serveUserUsage(w http.ResponseWriter, r *http.Request, owner string) {
	q := r.URL.Query()
	name := q.Get("name")
	loc, err := profileLocation(q.Get("timezone"))
	if len(q["name"]) != 1 || name == "" || len(name) > 255 || len(q["from"]) != 1 || len(q["until"]) != 1 || len(q["timezone"]) > 1 || err != nil {
		writeError(w, 400, "invalid_usage", "Укажите логин, период и часовой пояс.")
		return
	}
	from, e1 := reportBoundary(q.Get("from"), loc)
	until, e2 := reportBoundary(q.Get("until"), loc)
	if e1 != nil || e2 != nil || !from.Before(until) || from.Unix() < 0 {
		writeError(w, 400, "invalid_history_report_period", "Укажите начало и конец периода.")
		return
	}
	required := historyReadOwn
	if owner != name {
		required = historyReadAll
	}
	if !a.requirePermission(w, r, owner, required) {
		return
	}
	status := a.historyArchive.currentStatus()
	if status == nil {
		writeError(w, 404, "history_archive_disabled", "Архив истории отключён.")
		return
	}
	if status.Percent != 100 {
		writeError(w, 503, "history_archive_importing", "Первичный импорт истории ещё не завершён.")
		return
	}
	u, err := a.historyArchive.userUsage(r.Context(), name, historyFilters{from: from.Unix(), until: until.Unix()})
	if historyTimedOut(w, r) {
		return
	}
	if err != nil {
		logHistoryFailure(r.Context(), "report", err)
		writeError(w, 503, "history_unavailable", "История временно недоступна.")
		return
	}
	writeJSON(w, 200, map[string]any{"name": name, "executions": u.executions, "runtime_seconds": u.runtime, "cpu_seconds": u.cpu, "slot_seconds": u.slots, "peak_vmem_bytes": u.peak})
}
