package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	adminPreviewPath        = "/api/admin/actions/preview"
	adminConfirmPath        = "/api/admin/actions/confirm"
	adminConfirmationTTL    = time.Minute
	adminConfirmationSchema = `CREATE TABLE IF NOT EXISTS ageui_admin_confirmation(
 cluster TEXT NOT NULL, session_key BYTEA NOT NULL, ticket BYTEA NOT NULL,
 snapshot BYTEA NOT NULL, expires TIMESTAMPTZ NOT NULL, PRIMARY KEY(cluster,session_key))`
)

type adminActions struct {
	engine  *gridEngine
	busy    sync.Mutex
	mu      sync.Mutex
	pending map[[32]byte]adminConfirmation
}

type adminConfirmation struct {
	ticket, snapshot [32]byte
	expires          time.Time
}

// A new preview supersedes the previous one for this session. Keep only
// digests, including in HA where confirmation can reach a different API.
func (a *application) saveAdminPreview(ctx context.Context, key [32]byte, c adminConfirmation) error {
	if a.ha != nil {
		_, err := a.ha.db.ExecContext(ctx, `INSERT INTO ageui_admin_confirmation(cluster,session_key,ticket,snapshot,expires)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(cluster,session_key) DO UPDATE SET
 ticket=excluded.ticket,snapshot=excluded.snapshot,expires=excluded.expires`, a.ha.cluster, key[:], c.ticket[:], c.snapshot[:], c.expires)
		return err
	}
	m := a.admin
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		m.pending = make(map[[32]byte]adminConfirmation)
	}
	now := time.Now()
	for k, v := range m.pending {
		if !now.Before(v.expires) {
			delete(m.pending, k)
		}
	}
	if _, exists := m.pending[key]; !exists && len(m.pending) >= 4096 {
		return errors.New("too many pending confirmations")
	}
	m.pending[key] = c
	return nil
}

// Consume before revalidation. A failed or interrupted attempt cannot be
// retried with the same ticket, even if the operation transaction rolls back.
func (a *application) consumeAdminPreview(ctx context.Context, key, ticket [32]byte) ([]byte, error) {
	if a.ha != nil {
		var snapshot []byte
		err := a.ha.db.QueryRowContext(ctx, `DELETE FROM ageui_admin_confirmation
 WHERE cluster=$1 AND session_key=$2 AND ticket=$3 AND expires>now() RETURNING snapshot`, a.ha.cluster, key[:], ticket[:]).Scan(&snapshot)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return snapshot, err
	}
	m := a.admin
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.pending[key]
	if !ok || c.ticket != ticket {
		return nil, nil
	}
	delete(m.pending, key)
	if !time.Now().Before(c.expires) {
		return nil, nil
	}
	return c.snapshot[:], nil
}

// Serialize confirmations across the cluster until operations have more
// granular conflict domains. Preview requests never hold this lock.
func (a *application) lockAdminAction(ctx context.Context) (func(), error) {
	if a.ha == nil {
		if !a.admin.busy.TryLock() {
			return nil, nil
		}
		return a.admin.busy.Unlock, nil
	}
	tx, err := a.ha.actions.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var acquired bool
	err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(1741926043,hashtext($1))", a.ha.cluster).Scan(&acquired)
	if err != nil || !acquired {
		tx.Rollback()
		return nil, err
	}
	return func() { tx.Rollback() }, nil
}

// Require one login per line. Never interpret a diagnostic sentence as
// a list of privileged users, even if qconf returned success.
func (g *gridEngine) adminMembers(ctx context.Context, flag string) map[string]bool {
	output, ok := g.roleOutput(ctx, flag)
	if !ok {
		return nil
	}
	names := make(map[string]bool)
	for line := range strings.Lines(output) {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !oidcUsername.MatchString(name) {
			return nil
		}
		names[name] = true
	}
	return names
}

// Never substitute an AgeUI administrator assignment or cached profile
// role for explicit, current Grid Engine membership.
func (a *application) authorizeAdmin(w http.ResponseWriter, r *http.Request, owner, token string) bool {
	ctx := r.Context()
	g := a.admin.engine
	roles := gridRoles{managers: g.adminMembers(ctx, "-sm"), operators: g.adminMembers(ctx, "-so")}
	if roles.managers == nil || roles.operators == nil {
		return permissionResult(w, false, errors.New("role lookup failed"))
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Role = roles.role(owner)
	}
	ac := a.gridAccess(owner, roles.role(owner))
	if ac.roles&(managerMask|operatorMask) == 0 {
		return permissionResult(w, false, nil)
	}
	if a.permissions != nil {
		rules, err := a.permissions.store.readPermissions(ctx)
		if err != nil {
			return permissionResult(w, false, err)
		}
		ac.rules = rules
	}
	assigned, err := a.appRoles(ctx, owner)
	if err != nil {
		return permissionResult(w, false, err)
	}
	ac = ac.withAppRoles(assigned)
	current, ok, err := a.lookupSession(ctx, token)
	if err != nil {
		sessionUnavailable(w, err)
		return false
	}
	if !ok || current != owner {
		writeError(w, 401, "unauthorized", "Войдите в систему.")
		return false
	}
	return permissionResult(w, ac.can(adminOpen) && ac.can(nodesRead) && ac.can(queuesRead), ctx.Err())
}

type adminPlan struct {
	Action  string      `json:"action"`
	Node    string      `json:"node"`
	Targets []nodeQueue `json:"targets"`
}

// Only the read-only node check is registered. No client input is passed
// as an executable, option, Grid Engine expression or queue selector.
func (g *gridEngine) nodePlan(ctx context.Context, name string) (adminPlan, error) {
	nodes, err := g.nodeStatus(ctx, nodeResourceNames, nil)
	plan := adminPlan{Action: "check-node", Node: name}
	if err != nil {
		return plan, err
	}
	for _, node := range nodes {
		if node.Name != name {
			continue
		}
		if len(plan.Targets) > 0 || len(node.Queues) == 0 {
			return plan, errors.New("ambiguous or empty node")
		}
		for _, q := range node.Queues {
			if !complexNamePattern.MatchString(q.Name) || q.Total == nil || q.Used == nil || q.State == nil {
				return plan, errors.New("incomplete instance")
			}
			q.Name += "@" + name
			if n := len(plan.Targets); n > 0 && plan.Targets[n-1].Name == q.Name {
				return plan, errors.New("duplicate instance")
			}
			plan.Targets = append(plan.Targets, q)
		}
	}
	return plan, nil
}

func (a *application) serveAdminAction(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	if a.admin == nil {
		permissionResult(w, false, nil)
		return
	}
	confirm := r.URL.Path == adminConfirmPath
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	invalid := func() { writeError(w, 400, "invalid_admin_action", "Некорректный запрос.") }
	if r.URL.RawQuery != "" || r.ParseForm() != nil {
		invalid()
		return
	}
	form := r.PostForm
	node := form.Get("node")
	ticket := form.Get("confirmation")
	if len(form["action"]) != 1 || form.Get("action") != "check-node" || len(form["node"]) != 1 || len(node) > 255 || !complexNamePattern.MatchString(node) ||
		(!confirm && len(form) != 2) || (confirm && (len(form) != 3 || len(form["confirmation"]) != 1 || len(ticket) < 16 || len(ticket) > 128)) {
		invalid()
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Object = node
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	key := sha256.Sum256([]byte(a.clusterID + "\x00" + owner + "\x00" + token))
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	var prior []byte
	if confirm {
		unlock, err := a.lockAdminAction(ctx)
		if err != nil {
			haUnavailable(w)
			return
		}
		if unlock == nil {
			conflict()
			return
		}
		defer unlock()
		prior, err = a.consumeAdminPreview(ctx, key, sha256.Sum256([]byte(ticket)))
		if err != nil {
			haUnavailable(w)
			return
		}
		if prior == nil {
			conflict()
			return
		}
	}
	if !a.authorizeAdmin(w, r, owner, token) {
		return
	}
	plan, err := a.admin.engine.nodePlan(ctx, node)
	if err != nil {
		writeError(w, 503, "admin_snapshot_unavailable", "Состояние узла недоступно.")
		return
	}
	if len(plan.Targets) == 0 {
		writeError(w, 404, "node_not_found", "Узел не найден.")
		return
	}
	data, err := json.Marshal(plan)
	if err != nil {
		haUnavailable(w)
		return
	}
	snapshot := sha256.Sum256(data)
	if confirm && !bytes.Equal(prior, snapshot[:]) {
		conflict()
		return
	}
	// qhost can take several seconds. Check again before returning the
	// preview or accepting confirmation.
	if !a.authorizeAdmin(w, r, owner, token) {
		return
	}
	if confirm {
		a.limits.securityLog(r).InfoContext(ctx, "admin_preflight", "cluster", a.clusterID, "user", owner, "action", plan.Action, "node", node, "targets", len(plan.Targets), "result", "verified")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ticket = rand.Text()
	c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: snapshot, expires: time.Now().Add(adminConfirmationTTL)}
	if err := a.saveAdminPreview(ctx, key, c); err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, struct {
		adminPlan
		Confirmation string `json:"confirmation"`
		Expires      int64  `json:"expires"`
	}{plan, ticket, c.expires.Unix()})
}
