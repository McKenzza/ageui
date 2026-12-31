package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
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
	gridRoleChanges bool
	queueChanges    bool
	engine          *gridEngine
	busy            sync.Mutex
	mu              sync.Mutex
	pending         map[[32]byte]adminConfirmation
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
	err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(1741926044,hashtext($1))", a.ha.cluster).Scan(&acquired)
	if err != nil || !acquired {
		tx.Rollback()
		return nil, err
	}
	return func() { tx.Rollback() }, nil
}

// Keep the cluster lock through revalidation, execution and read-back.
func (a *application) takeAdminConfirmation(w http.ResponseWriter, ctx context.Context, key [32]byte, ticket string) ([]byte, func()) {
	unlock, err := a.lockAdminAction(ctx)
	if err == nil && unlock != nil {
		var prior []byte
		prior, err = a.consumeAdminPreview(ctx, key, sha256.Sum256([]byte(ticket)))
		if err == nil && prior != nil {
			return prior, unlock
		}
		unlock()
	}
	if err != nil {
		haUnavailable(w)
	} else {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	return nil, nil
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
func (a *application) authorizeAdmin(w http.ResponseWriter, r *http.Request, owner, token string, change bool, currentAccess *access) bool {
	var entry *auditEntry
	if aw, ok := w.(*auditWriter); ok {
		entry = &aw.entry
	}
	ac, err := a.adminAccess(r.Context(), owner, token, change, entry)
	if errors.Is(err, errAdminSession) {
		writeError(w, 401, "unauthorized", "Войдите в систему.")
		return false
	}
	if errors.Is(err, errRefreshUnavailable) {
		sessionUnavailable(w, err)
		return false
	}
	if currentAccess != nil {
		*currentAccess = ac
	}
	return permissionResult(w, ac.roles != 0, err)
}

var errAdminSession = errors.New("admin session ended")

func (a *application) adminAccess(ctx context.Context, owner, token string, change bool, entry *auditEntry) (access, error) {
	ac, err := a.gridAdminAccess(ctx, owner, entry)
	if err != nil || ac.roles == 0 {
		return access{}, err
	}
	current, ok, err := a.lookupSession(ctx, token)
	if err != nil {
		return access{}, err
	}
	if !ok || current != owner {
		return access{}, errAdminSession
	}
	if (change && !ac.can(nodesManage)) || !ac.can(adminOpen) || !ac.can(nodesRead) || !ac.can(queuesRead) {
		return access{}, nil
	}
	return ac, ctx.Err()
}

type queueImpact struct {
	Count int      `json:"count"`
	Jobs  []string `json:"jobs"`
}

type adminPlan struct {
	Slots   int                    `json:"slots,omitempty"`
	Impact  map[string]queueImpact `json:"impact,omitempty"`
	Reason  string                 `json:"reason,omitempty"`
	DrainID string                 `json:"drainId,omitempty"`
	Action  string                 `json:"action"`
	Node    string                 `json:"node"`
	Targets []nodeQueue            `json:"targets"`
}

// Keep job identities in the ticket digest even when the caller can only
// see counts. A replacement job can occupy exactly the same number of slots.
type queueTask struct {
	Instance, Owner, Label, Submitted, Status string
}

func (g *gridEngine) queueTasks(ctx context.Context, plan adminPlan) ([]queueTask, error) {
	names := make([]string, len(plan.Targets))
	for i, q := range plan.Targets {
		names[i] = q.Name
	}
	jobs, err := g.queryJobs(ctx, "*", "-f", "-g", "t", "-q", strings.Join(names, ","))
	if err != nil {
		return nil, err
	}
	unique := map[queueTask]bool{}
	counts := map[string]int{}
	var tasks []queueTask
	for owner, list := range jobs {
		for _, j := range list {
			if j.Node == nil || j.Queue == nil || plan.Node != "" && *j.Node != plan.Node {
				continue
			}
			name := *j.Queue + "@" + *j.Node
			if !slices.Contains(names, name) {
				continue
			}
			label := strconv.Itoa(j.ID)
			if j.Tasks != "" {
				label += "." + j.Tasks
			}
			task := queueTask{name, owner, label, j.SubmissionTime, j.Status}
			if !unique[task] {
				unique[task] = true
				counts[name]++
				tasks = append(tasks, task)
			}
		}
	}
	for _, q := range plan.Targets {
		if (*q.Used > 0) != (counts[q.Name] > 0) {
			return nil, errors.New("inconsistent queue jobs")
		}
	}
	slices.SortFunc(tasks, func(a, b queueTask) int {
		return cmp.Or(cmp.Compare(a.Instance, b.Instance), cmp.Compare(a.Label, b.Label), cmp.Compare(a.Owner, b.Owner), cmp.Compare(a.Submitted, b.Submitted), cmp.Compare(a.Status, b.Status))
	})
	return tasks, nil
}

func (p *adminPlan) showImpact(tasks []queueTask, owner string, ac access) {
	p.Impact = make(map[string]queueImpact, len(p.Targets))
	for _, q := range p.Targets {
		p.Impact[q.Name] = queueImpact{Jobs: []string{}}
	}
	for _, task := range tasks {
		impact := p.Impact[task.Instance]
		impact.Count++
		if len(impact.Jobs) < 50 && (ac.can(jobsReadAll) || task.Owner == owner && ac.can(jobsReadOwn)) {
			impact.Jobs = append(impact.Jobs, task.Label)
		}
		p.Impact[task.Instance] = impact
	}
}

func queueActionAllowed(action, state string) bool {
	switch action {
	case "set-queue-slots", "configure-queue":
		return true
	case "clear-queue-errors":
		return strings.Contains(state, "E")
	case "suspend-queues":
		return !strings.ContainsAny(state, "sSCA")
	case "resume-queues":
		return strings.Contains(state, "s") && !strings.ContainsAny(state, "SCA")
	case "enable-queues":
		return strings.Contains(state, "d")
	case "disable-queues":
		return !strings.Contains(state, "d")
	}
	return false
}

// Construct selectors only from exact names in a fresh qhost response.
func (g *gridEngine) nodePlan(ctx context.Context, name string) (adminPlan, error) {
	nodes, err := g.nodeStatus(ctx, nodeResourceNames, nil)
	if err != nil {
		return adminPlan{}, err
	}
	return planForNode(nodes, name)
}

func planForNode(nodes []nodeStatus, name string) (adminPlan, error) {
	plan := adminPlan{Action: "check-node", Node: name}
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
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	invalid := func() { writeError(w, 400, "invalid_admin_action", "Некорректный запрос.") }
	if r.URL.RawQuery != "" || r.ParseForm() != nil {
		invalid()
		return
	}
	form := r.PostForm
	node := form.Get("node")
	ticket := form.Get("confirmation")
	action := form.Get("action")
	if op, ok := gridRoleOperations[action]; ok {
		a.serveGridRoleAction(w, r, owner, token, op)
		return
	}
	if form.Get("batch") == "jobs" {
		a.serveJobBatch(w, r, owner, token)
		return
	}
	if action == "cancel-job" || action == "job-priority" || action == "set-job-priority" || action == "hold-job" || action == "release-job" || executionJobAction(action) {
		a.serveAdminJob(w, r, owner, token)
		return
	}
	execution := action == "suspend-queues" || action == "resume-queues"
	resize := action == "set-queue-slots"
	queueAction := resize || execution || action == "clear-queue-errors" || action == "enable-queues" || action == "disable-queues"
	drainAction := action == "drain" || action == "cancel-drain"
	configEdit := action == "configure-queue"
	change := queueAction || drainAction || configEdit
	fields := 2
	_, bulk := form["batch"]
	scope := form.Get("scope")
	if configEdit {
		fields = 5
		if bulk || !validQueueEdit(form) {
			invalid()
			return
		}
	}
	if _, ok := form["scope"]; ok {
		if len(form["scope"]) != 1 || (scope != "queue" && scope != "instance") || bulk || !queueAction || resize || len(form["queue"]) != 1 {
			invalid()
			return
		}
		fields++
		if scope == "queue" {
			if len(form["node"]) != 0 {
				invalid()
				return
			}
			fields--
		}
	}
	if bulk {
		fields++
		if !change || len(form["batch"]) != 1 || form.Get("batch") != "1" || len(form["node"]) < 1 || len(form["node"]) > 64 || queueAction && len(form["queue"]) != 1 {
			invalid()
			return
		}
		slices.Sort(form["node"])
		for i, n := range form["node"] {
			if len(n) > 255 || !complexNamePattern.MatchString(n) || i > 0 && n == form["node"][i-1] {
				invalid()
				return
			}
		}
	}
	reason := strings.TrimSpace(form.Get("reason"))
	if action == "drain" {
		fields++
		if len(form["reason"]) != 1 || !validAdminReason(reason) {
			invalid()
			return
		}
	}
	selected := form["queue"]
	var slots int
	if resize {
		fields++
		raw := form.Get("slots")
		n, err := strconv.ParseUint(raw, 10, 16)
		if len(selected) != 1 || len(form["slots"]) != 1 || err != nil || n == 0 || strconv.Itoa(int(n)) != raw {
			invalid()
			return
		}
		slots = int(n)
	}
	if queueAction {
		fields++
		if len(selected) == 0 || len(selected) > 64 {
			invalid()
			return
		}
		slices.Sort(selected)
		for i, q := range selected {
			if len(q) > 255 || !complexNamePattern.MatchString(q) || (i > 0 && selected[i-1] == q) {
				invalid()
				return
			}
		}
	}
	if len(form["action"]) != 1 || (!change && action != "check-node") || (!configEdit && scope != "queue" && ((!bulk && len(form["node"]) != 1) || len(node) > 255 || !complexNamePattern.MatchString(node))) ||
		(!confirm && len(form) != fields) || (confirm && (len(form) != fields+1 || len(form["confirmation"]) != 1 || len(ticket) < 16 || len(ticket) > 128)) {
		invalid()
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Object = node
		if configEdit {
			aw.entry.Object = selected[0]
		}
		if change {
			aw.entry.Action = action + ".preview"
			if confirm {
				aw.entry.Action = action + ".confirm"
			}
			if !configEdit {
				aw.entry.Before = strings.Join(selected, ", ")
			}
		}
	}
	if change && (!a.admin.queueChanges || drainAction && a.shares == nil) {
		permissionResult(w, false, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	key := sha256.Sum256([]byte(a.clusterID + "\x00" + owner + "\x00" + token))
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	if bulk {
		if a.shares == nil || a.auditDays <= 0 {
			permissionResult(w, false, nil)
			return
		}
		a.serveBatch(w, r, owner, token, key, batchSpec{Action: action, Nodes: form["node"], Queue: form.Get("queue"), Slots: slots, Reason: reason})
		return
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
	var ac access
	authorize := func() bool {
		if !a.authorizeAdmin(w, r, owner, token, change && !configEdit && scope == "", &ac) {
			return false
		}
		if configEdit {
			return permissionResult(w, ac.roles&managerMask != 0 && ac.can(queuesConfigure), nil)
		}
		if scope != "" {
			return permissionResult(w, ac.can(queuesManage), nil)
		}
		return !resize || permissionResult(w, ac.roles&managerMask != 0, nil)
	}
	if !authorize() {
		return
	}
	if configEdit {
		a.serveQueueEdit(w, r, owner, key, prior, authorize)
		return
	}
	if scope != "" {
		a.serveQueueState(w, r, owner, key, prior, batchSpec{Scope: scope, Action: action, Queue: selected[0], Nodes: form["node"]}, authorize)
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
	if change {
		plan.Action = action
		var d *nodeDrain
		if a.shares != nil {
			d, err = a.shares.drain(ctx, node)
			if err != nil {
				haUnavailable(w)
				return
			}
		}
		if plan.selectQueues(d, selected, reason, slots) != "" {
			conflict()
			return
		}
		if drainAction {
			for _, q := range plan.Targets {
				selected = append(selected, strings.TrimSuffix(q.Name, "@"+node))
			}
			if aw, ok := w.(*auditWriter); ok {
				aw.entry.Before = strings.Join(selected, ", ")
				aw.entry.Reason = plan.Reason
			}
		}
	}
	if resize {
		q := plan.Targets[0]
		if aw, ok := w.(*auditWriter); ok {
			aw.entry.Object = q.Name
			aw.entry.Before = strconv.Itoa(*q.Total)
			aw.entry.After = strconv.Itoa(slots)
		}
	}
	var tasks []queueTask
	if execution {
		tasks, err = a.admin.engine.queueTasks(ctx, plan)
		if err != nil {
			writeError(w, 503, "admin_snapshot_unavailable", "Состояние задач недоступно.")
			return
		}
	}
	data, err := json.Marshal(struct {
		adminPlan
		Tasks []queueTask `json:"tasks,omitempty"`
	}{plan, tasks})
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
	if !authorize() {
		return
	}
	if confirm {
		event, result := "admin_preflight", "verified"
		if change {
			if err := a.applyQueues(ctx, plan, owner); err != nil {
				a.limits.securityLog(r).WarnContext(ctx, "admin_queue_change", "cluster", a.clusterID, "user", owner, "action", plan.Action, "node", node, "queues", selected, "result", "failed")
				writeError(w, 502, "admin_queue_change_failed", "Проверьте состояние очередей перед повторной попыткой.")
				return
			}
			event, result = "admin_queue_change", "submitted"
		}
		a.limits.securityLog(r).InfoContext(ctx, event, "cluster", a.clusterID, "user", owner, "action", plan.Action, "node", node, "targets", len(plan.Targets), "queues", selected, "result", result)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if execution {
		plan.showImpact(tasks, owner, ac)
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

// A read-back can show a partial change across queue instances.
func (plan adminPlan) observedQueueChanges(nodes []nodeStatus) int {
	states := make(map[string]nodeQueue)
	for _, node := range nodes {
		for _, queue := range node.Queues {
			states[queue.Name+"@"+node.Name] = queue
		}
	}
	matched := 0
	for _, target := range plan.Targets {
		q, ok := states[target.Name]
		if !ok || q.State == nil {
			continue
		}
		var applied bool
		switch plan.Action {
		case "set-queue-slots":
			applied = q.Total != nil && *q.Total == plan.Slots
		case "clear-queue-errors":
			applied = !strings.Contains(*q.State, "E")
		case "suspend-queues":
			applied = strings.Contains(*q.State, "s")
		case "resume-queues":
			applied = !strings.Contains(*q.State, "s")
		case "disable-queues", "drain":
			applied = strings.Contains(*q.State, "d")
		case "enable-queues", "cancel-drain":
			applied = !strings.Contains(*q.State, "d")
		}
		if applied {
			matched++
		}
	}
	return matched
}

// A single bounded invocation avoids interleaving requests. A nonzero
// exit may mean partial application, so never retry the command automatically.
func (g *gridEngine) changeNodeQueues(parent context.Context, plan adminPlan) (result error) {
	defer func() {
		if errors.Is(result, errAgentUncertain) {
			check, cancel := context.WithTimeout(context.WithoutCancel(parent), gridEngineTimeout)
			defer cancel()
			nodes, err := g.drainNodes(check)
			slog.Warn("agent_queue_outcome_unknown", "read_back", err == nil, "targets", len(plan.Targets), "matching", plan.observedQueueChanges(nodes))
		}
	}()
	ctx, cancel := context.WithTimeout(parent, gridEngineTimeout)
	defer cancel()
	ctx = expectedWrite(ctx, agentWrite{Expected: stateDigest(plan.Targets)})
	if plan.Action == "set-queue-slots" {
		// Override only this host, preserving the queue default and other hosts.
		queue := strings.TrimSuffix(plan.Targets[0].Name, "@"+plan.Node)
		value := "[" + plan.Node + "=" + strconv.Itoa(plan.Slots) + "]"
		cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), "-mattr", "queue", "slots", value, queue)
		cmd.Env = g.env
		return g.run(ctx, cmd)
	}
	var flag string
	switch plan.Action {
	case "clear-queue-errors":
		flag = "-cq"
	case "suspend-queues":
		flag = "-sq"
	case "resume-queues":
		flag = "-usq"
	case "enable-queues", "cancel-drain":
		flag = "-e"
	case "disable-queues", "drain":
		flag = "-d"
	default:
		return errors.New("unknown queue operation")
	}
	names := make([]string, len(plan.Targets))
	for i, q := range plan.Targets {
		names[i] = q.Name
	}
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qmod"), flag, strings.Join(names, ","))
	cmd.Env = g.env
	return g.run(ctx, cmd)
}

// selectQueues applies the same eligibility rules to individual and batch changes.
func (p *adminPlan) selectQueues(d *nodeDrain, selected []string, reason string, slots int) string {
	if (d != nil) != (p.Action == "cancel-drain") {
		return "batchDrainConflict"
	}
	if p.Action == "drain" || p.Action == "cancel-drain" {
		p.Reason = reason
		if d != nil {
			p.DrainID = d.ID
			p.Reason = d.Reason
		}
		p.Targets = slices.DeleteFunc(p.Targets, func(q nodeQueue) bool {
			disabled := strings.Contains(*q.State, "d")
			if d == nil {
				return disabled
			}
			return !disabled || !slices.Contains(d.Targets, q.Name)
		})
		return ""
	}
	p.Targets = slices.DeleteFunc(p.Targets, func(q nodeQueue) bool { return !slices.Contains(selected, strings.TrimSuffix(q.Name, "@"+p.Node)) })
	if len(p.Targets) != len(selected) {
		return "batchMissing"
	}
	for _, q := range p.Targets {
		if !queueActionAllowed(p.Action, *q.State) {
			return "batchState"
		}
	}
	if p.Action == "set-queue-slots" {
		q := p.Targets[0]
		if q.Reserved == nil || slots == *q.Total || slots < *q.Used || slots-*q.Used < *q.Reserved {
			return "adminSlotsConflict"
		}
		p.Slots = slots
	}
	return ""
}

func validAdminReason(reason string) bool {
	return reason != "" && utf8.ValidString(reason) && utf8.RuneCountInString(reason) <= 256 && strings.IndexFunc(reason, unicode.IsControl) < 0
}

func (a *application) gridAdminAccess(ctx context.Context, owner string, entry *auditEntry) (access, error) {
	g := a.admin.engine
	roles := gridRoles{managers: g.adminMembers(ctx, "-sm"), operators: g.adminMembers(ctx, "-so")}
	if roles.managers == nil || roles.operators == nil {
		return access{}, errors.New("role lookup failed")
	}
	if entry != nil {
		entry.Role = roles.role(owner)
	}
	ac := a.gridAccess(owner, roles.role(owner))
	if ac.roles&(managerMask|operatorMask) == 0 {
		return access{}, nil
	}
	if a.permissions != nil {
		rules, err := a.permissions.store.readPermissions(ctx)
		if err != nil {
			return access{}, err
		}
		ac.rules = rules
	}
	assigned, err := a.appRoles(ctx, owner)
	if err != nil {
		return access{}, err
	}
	ac = ac.withAppRoles(assigned)
	return ac, ctx.Err()
}
