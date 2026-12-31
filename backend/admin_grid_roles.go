package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type gridRoleOperation struct {
	flag         string
	manager, add bool
}

var gridRoleOperations = map[string]gridRoleOperation{
	"add-manager":     {"-am", true, true},
	"remove-manager":  {"-dm", true, false},
	"add-operator":    {"-ao", false, true},
	"remove-operator": {"-do", false, false},
}

type gridMembership struct {
	Manager  bool `json:"manager"`
	Operator bool `json:"operator"`
}

func (roles *gridRoles) membership(name string) gridMembership {
	return gridMembership{roles.managers[name], roles.operators[name]}
}

func (m gridMembership) label() string {
	if m.Manager && m.Operator {
		return "manager, operator"
	}
	if m.Manager {
		return "manager"
	}
	if m.Operator {
		return "operator"
	}
	return "user"
}

type gridRolePlan struct {
	Action string         `json:"action"`
	User   string         `json:"user"`
	Before gridMembership `json:"before"`
	After  gridMembership `json:"after"`
}

func (a *application) gridRoleEnabled(actor string) bool {
	return a.admin != nil && a.admin.gridRoleChanges && a.admin.engine != nil && a.adminUsers[actor] && a.shares != nil && a.shares.postgres && a.auditDays > 0
}

func (g *gridEngine) currentMembers(ctx context.Context) *gridRoles {
	return &gridRoles{operators: g.adminMembers(ctx, "-so"), managers: g.adminMembers(ctx, "-sm")}
}

// The caller has already checked Origin, session and admin.open. Require both
// delegation rights in AgeUI and an explicit, live manager entry in Grid Engine.
func (a *application) serveGridRoleAction(w http.ResponseWriter, r *http.Request, actor, token string, op gridRoleOperation) {
	form := r.PostForm
	confirm := r.URL.Path == adminConfirmPath
	action, name, ticket := form.Get("action"), form.Get("user"), form.Get("confirmation")
	aw, audited := w.(*auditWriter)
	if audited {
		aw.entry.Action = action + ".preview"
		if confirm {
			aw.entry.Action = action + ".confirm"
		}
		if oidcUsername.MatchString(name) {
			aw.entry.Object = name
		}
	}
	if !audited || !a.gridRoleEnabled(actor) || name == actor || strings.EqualFold(name, "root") {
		permissionResult(w, false, nil)
		return
	}
	if len(form["action"]) != 1 || len(form["user"]) != 1 || !oidcUsername.MatchString(name) ||
		(!confirm && len(form) != 2) || (confirm && (len(form) != 3 || len(form["confirmation"]) != 1 || len(ticket) < 16 || len(ticket) > 128)) {
		writeError(w, 400, "invalid_admin_action", "Проверьте логин и действие.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	key := sha256.Sum256([]byte(a.clusterID + "\x00" + actor + "\x00" + token))
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	var prior []byte
	if confirm {
		var unlock func()
		prior, unlock = a.takeAdminConfirmation(w, ctx, key, ticket)
		if unlock == nil {
			return
		}
		defer unlock()
	}
	if !a.confirmPermission(w, r, actor, adminUsersManage) {
		return
	}
	g := a.admin.engine
	previous := a.roles.Load()
	roles := g.currentMembers(ctx)
	a.roles.CompareAndSwap(previous, roles)
	if roles.managers == nil || roles.operators == nil {
		writeError(w, 503, "grid_roles_unavailable", "Списки ролей Grid Engine недоступны.")
		return
	}
	aw.entry.Role = roles.role(actor)
	if !roles.managers[actor] {
		permissionResult(w, false, nil)
		return
	}
	plan := gridRolePlan{Action: action, User: name, Before: roles.membership(name)}
	plan.After = plan.Before
	if op.manager {
		plan.After.Manager = op.add
	} else {
		plan.After.Operator = op.add
	}
	aw.entry.Before = plan.Before.label()
	aw.entry.After = plan.After.label()
	if plan.Before == plan.After {
		conflict()
		return
	}
	raw, _ := json.Marshal(plan)
	snapshot := sha256.Sum256(raw)
	if !a.sessionValid(w, r, token) {
		return
	}
	if !confirm {
		ticket = rand.Text()
		c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: snapshot, expires: time.Now().Add(adminConfirmationTTL)}
		if err := a.saveAdminPreview(ctx, key, c); err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, struct {
			gridRolePlan
			Confirmation string `json:"confirmation"`
			Expires      int64  `json:"expires"`
		}{plan, ticket, c.expires.Unix()})
		return
	}
	if !bytes.Equal(prior, snapshot[:]) {
		conflict()
		return
	}
	run, stop := context.WithTimeout(ctx, gridEngineTimeout)
	cmd := exec.CommandContext(run, filepath.Join(filepath.Dir(g.qstat), "qconf"), op.flag, name)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	run = expectedWrite(run, agentWrite{Expected: stateDigest(plan.Before)})
	err := g.run(run, cmd)
	stop()
	// A nonzero exit or client disconnect can still leave a changed cluster.
	// Reconcile both lists once, without retrying the mutation.
	verify, finish := context.WithTimeout(context.WithoutCancel(ctx), gridEngineTimeout)
	defer finish()
	actual := g.currentMembers(verify)
	a.roles.Store(actual)
	verified := actual.managers != nil && actual.operators != nil
	aw.entry.After = "unknown"
	if verified {
		aw.entry.After = actual.membership(name).label()
	}
	if err != nil || !verified || actual.membership(name) != plan.After {
		writeError(w, 502, "grid_role_unverified", "Проверьте роли в Grid Engine перед повторной попыткой.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
