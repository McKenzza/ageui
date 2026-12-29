package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
)

const maintenancePath = "/api/admin/maintenance"

// Legacy reservations contain node names. New reservations use a unique
// window key so the original schema can also store adjacent windows.
const maintenanceSchema = `CREATE TABLE IF NOT EXISTS ageui_maintenance(
 cluster_id TEXT NOT NULL,id TEXT NOT NULL,revision TEXT NOT NULL,reservation TEXT,
 state TEXT NOT NULL,due BIGINT NOT NULL,content TEXT NOT NULL,changed BIGINT NOT NULL,actor TEXT NOT NULL,
 PRIMARY KEY(cluster_id,id), UNIQUE(cluster_id,reservation))`

type maintenanceTarget struct {
	Node     string         `json:"node"`
	Queues   []string       `json:"queues"`
	Partial  bool           `json:"partial,omitempty"`
	Progress *drainProgress `json:"progress,omitempty"`
	Restored bool           `json:"restored,omitempty"`
}

type maintenance struct {
	RetryPending bool                `json:"retryPending,omitempty"`
	Reminders    []int64             `json:"reminders,omitempty"` // minutes before Drain
	Targets      []maintenanceTarget `json:"targets,omitempty"`
	ID           string              `json:"id"`
	Revision     string              `json:"revision"`
	Node         string              `json:"node"`
	Queues       []string            `json:"queues"`
	Title        string              `json:"title"`
	Body         string              `json:"body"`
	Warn         int64               `json:"warn"`
	Drain        int64               `json:"drain"`
	Start        int64               `json:"start"`
	End          int64               `json:"end"`
	Owner        string              `json:"owner"`
	State        string              `json:"state,omitempty"`
	Changed      int64               `json:"changed,omitempty"`
	Actor        string              `json:"actor,omitempty"`
	Progress     *drainProgress      `json:"progress,omitempty"`
}

func (m maintenance) resources() []maintenanceTarget {
	if len(m.Targets) > 0 {
		return m.Targets
	}
	return []maintenanceTarget{{Node: m.Node, Queues: m.Queues}}
}

func (m *maintenance) normalize() bool {
	targets := m.resources()
	if m.Targets != nil && len(m.Targets) == 0 || len(targets) > 64 {
		return false
	}
	seen := map[string]bool{}
	for i := range targets {
		t := &targets[i]
		if seen[t.Node] || len(t.Node) > 255 || !complexNamePattern.MatchString(t.Node) || len(t.Queues) == 0 || len(t.Queues) > 256 {
			return false
		}
		seen[t.Node] = true
		t.Progress, t.Restored = nil, false
		slices.Sort(t.Queues)
		for j, q := range t.Queues {
			if !complexNamePattern.MatchString(q) || j > 0 && q == t.Queues[j-1] {
				return false
			}
		}
	}
	m.Node, m.Queues = targets[0].Node, targets[0].Queues
	return true
}

func (m maintenance) valid(now int64) bool {
	if len(m.Reminders) > 2 {
		return false
	}
	for i, minutes := range m.Reminders {
		if minutes != 1440 && minutes != 60 || i > 0 && minutes == m.Reminders[0] || m.Drain-minutes*60 <= max(now, m.Warn) {
			return false
		}
	}
	return strings.TrimSpace(m.Title) != "" && len(m.Title) <= 256 && !strings.ContainsAny(m.Title, "\r\n\x00") &&
		strings.TrimSpace(m.Body) != "" && len(m.Body) <= 4000 && !strings.ContainsRune(m.Body, 0) &&
		m.Warn > 0 && m.Warn <= m.Drain && now < m.Drain && m.Drain <= m.Start && m.Start < m.End && m.End <= 253402300799
}

func (m maintenance) plans(nodes []nodeStatus) ([]adminPlan, error) {
	var plans []adminPlan
	for _, t := range m.resources() {
		p, err := planForNode(nodes, t.Node)
		if err != nil {
			return nil, err
		}
		if t.Partial {
			p.Targets = slices.DeleteFunc(p.Targets, func(q nodeQueue) bool { return !slices.Contains(t.Queues, strings.TrimSuffix(q.Name, "@"+t.Node)) })
		}
		if len(p.Targets) != len(t.Queues) || len(p.Targets) == 0 {
			return nil, errors.New("node changed")
		}
		for _, q := range p.Targets {
			if !slices.Contains(t.Queues, strings.TrimSuffix(q.Name, "@"+t.Node)) {
				return nil, errors.New("queues changed")
			}
		}
		p.Action = "drain"
		p.selectQueues(nil, nil, m.Title, 0)
		plans = append(plans, p)
	}
	return plans, nil
}

// Serialize the overlap check and insert across API instances. SQLite takes
// its writer lock on the first write, even if the statement matches no rows.
func (s *jobShareStore) lockCalendar(ctx context.Context, tx *sql.Tx) error {
	if s.postgres {
		_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1741926045,hashtext($1))", s.cluster)
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE ageui_maintenance SET actor=actor WHERE 1=0")
	return err
}

func (s *jobShareStore) checkWindow(ctx context.Context, tx *sql.Tx, m maintenance) error {
	wanted := map[string]bool{}
	for _, t := range m.resources() {
		wanted[t.Node] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT content FROM ageui_maintenance WHERE cluster_id=$1 AND state IN ('planned','active') AND due<$2`, s.cluster, m.End)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var other maintenance
		if err = json.Unmarshal([]byte(raw), &other); err != nil {
			return err
		}
		if other.ID == m.ID || other.End <= m.Drain {
			continue
		}
		for _, t := range other.resources() {
			if wanted[t.Node] {
				return errSchedule
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	// A manual drain has no expected end. Scheduled drains were checked above.
	rows, err = tx.QueryContext(ctx, `SELECT d.node FROM ageui_drain d LEFT JOIN ageui_maintenance m ON m.cluster_id=d.cluster_id AND m.id=d.run_id WHERE d.cluster_id=$1 AND m.id IS NULL`, s.cluster)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		if wanted[name] {
			return errSchedule
		}
	}
	return rows.Err()
}

func (s *jobShareStore) calendar(ctx context.Context) ([]maintenance, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.content,m.state,m.changed,m.actor,d.node,d.progress FROM
 (SELECT * FROM ageui_maintenance WHERE cluster_id=$1 ORDER BY (reservation IS NULL),due DESC,id LIMIT 200) m
 LEFT JOIN ageui_drain d ON d.cluster_id=m.cluster_id AND d.run_id=m.id
 ORDER BY (m.reservation IS NULL),m.due DESC,m.id,d.node`, s.cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []maintenance{}
	var last string
	for rows.Next() {
		var raw, state, actor string
		var changed int64
		var node, progress sql.NullString
		if err = rows.Scan(&raw, &state, &changed, &actor, &node, &progress); err != nil {
			return nil, err
		}
		if raw != last || len(list) == 0 {
			var m maintenance
			if err = json.Unmarshal([]byte(raw), &m); err != nil {
				return nil, err
			}
			m.State, m.Actor, m.Changed = state, actor, changed
			m.RetryPending = m.RetryPending && state == "active"
			for i := range m.Targets {
				m.Targets[i].Restored = state == "active" || state == "done"
			}
			list = append(list, m)
			last = raw
		}
		if !node.Valid {
			continue
		}
		m := &list[len(list)-1]
		var p *drainProgress
		if progress.Valid {
			if err = json.Unmarshal([]byte(progress.String), &p); err != nil {
				return nil, err
			}
		}
		if node.String == m.Node {
			m.Progress = p
		}
		for i, t := range m.Targets {
			if t.Node == node.String {
				m.Targets[i].Progress = p
				m.Targets[i].Restored = false
			}
		}
	}
	return list, rows.Err()
}

func (a *application) serveMaintenance(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	s := a.shares
	if s == nil || a.admin == nil || !a.admin.queueChanges {
		permissionResult(w, false, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	var ac access
	if !a.authorizeAdmin(w, r.WithContext(ctx), owner, token, true, &ac) || !permissionResult(w, ac.can(adminAnnouncements), nil) {
		return
	}
	if r.Method == "GET" {
		list, err := s.calendar(ctx)
		if err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, list)
		return
	}
	var in struct {
		maintenance
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	invalid := func() {
		writeError(w, 400, "invalid_maintenance", "Проверьте параметры обслуживания.")
	}
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !slices.Contains([]string{"save", "cancel", "extend", "start", "retry"}, in.Action) ||
		(in.ID == "") != (in.Revision == "") || in.Action != "save" && in.ID == "" ||
		(in.Action == "start" || in.Action == "retry") && !in.Confirm ||
		in.Action == "extend" && (in.End <= 0 || in.End > 253402300799) {
		invalid()
		return
	}
	m := in.maintenance
	m.RetryPending = false
	m.Owner, m.State, m.Actor, m.Changed, m.Progress = owner, "", "", 0, nil
	conflict := func() {
		writeError(w, 409, "maintenance_conflict", "Проверьте расписание и состояние узла.")
	}
	if in.Action == "save" {
		if !m.normalize() || !m.valid(time.Now().Unix()) {
			invalid()
			return
		}
		nodes, err := a.admin.engine.drainNodes(ctx)
		if err != nil {
			haUnavailable(w)
			return
		}
		if _, err = m.plans(nodes); err != nil {
			conflict()
			return
		}
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Action = "maintenance." + in.Action
		aw.entry.Object = m.ID
		if in.Action == "save" {
			var names []string
			for _, t := range m.resources() {
				names = append(names, t.Node)
			}
			aw.entry.Object = strings.Join(names, ", ")
		}
	}
	var err error
	switch in.Action {
	case "save", "cancel":
		err = s.schedule(ctx, m, in.Action)
	default:
		err = a.manageWindow(ctx, m, in.Action, owner, token)
	}
	if errors.Is(err, errAdminSession) {
		writeError(w, 401, "unauthorized", "Войдите в систему.")
		return
	}
	if errors.Is(err, errMaintenanceDenied) {
		permissionResult(w, false, nil)
		return
	}
	if errors.Is(err, errDrainUncertain) {
		writeError(w, 502, "maintenance_uncertain", "Проверьте состояние очередей.")
		return
	}
	if errors.Is(err, errSchedule) {
		conflict()
		return
	}
	if err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, true)
}

var errSchedule = errors.New("schedule changed")

func singleChange(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errSchedule
	}
	return nil
}

func (s *jobShareStore) schedule(ctx context.Context, m maintenance, action string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.lockCalendar(ctx, tx); err != nil {
		return err
	}
	now := time.Now().Unix()
	if m.ID != "" {
		// A legacy editor only sees the first node. Refuse silent loss of
		// additional nodes or queue scope when replacing a newer schedule.
		if action == "save" && len(m.Targets) == 0 {
			var previous string
			err = tx.QueryRowContext(ctx, "SELECT content FROM ageui_maintenance WHERE cluster_id=$1 AND id=$2 AND revision=$3", s.cluster, m.ID, m.Revision).Scan(&previous)
			if errors.Is(err, sql.ErrNoRows) {
				return errSchedule
			}
			if err != nil {
				return err
			}
			var old maintenance
			if err = json.Unmarshal([]byte(previous), &old); err != nil {
				return err
			}
			if len(old.Targets) > 1 || len(old.Targets) == 1 && old.Targets[0].Partial {
				return errSchedule
			}
		}
		err = singleChange(tx.ExecContext(ctx, `UPDATE ageui_maintenance SET state='cancelled',reservation=NULL,actor=$1,changed=$2 WHERE cluster_id=$3 AND id=$4 AND revision=$5 AND state IN ('planned','failed')`, m.Owner, now, s.cluster, m.ID, m.Revision))
		if err != nil {
			return err
		}
		if err = s.endWarning(ctx, tx, m.ID); err != nil {
			return err
		}
		if action == "cancel" {
			return tx.Commit()
		}
	}
	if !m.valid(now) {
		return errSchedule
	}
	if err = s.checkWindow(ctx, tx, m); err != nil {
		return err
	}
	m.ID, m.Revision = rand.Text(), rand.Text()
	raw, _ := json.Marshal(m)
	err = singleChange(tx.ExecContext(ctx, `INSERT INTO ageui_maintenance(cluster_id,id,revision,reservation,state,due,content,changed,actor)
 VALUES($1,$2,$3,$4,'planned',$5,$6,$7,$8) ON CONFLICT DO NOTHING`, s.cluster, m.ID, m.Revision, "window:"+m.ID, m.Drain, string(raw), now, m.Owner))
	if err != nil {
		return err
	}
	content, err := m.warningContent()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ageui_announcements(cluster_id,id,revision,content,starts,ends,draft) VALUES($1,$2,$3,$4,$5,$6,FALSE)`, s.cluster, m.ID, m.Revision, content, m.Warn, m.End)
	if err != nil {
		return err
	}
	for _, minutes := range m.Reminders {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_maintenance_reminders(cluster_id,id,revision,due,drain_at) VALUES($1,$2,$3,$4,$5)`, s.cluster, m.ID, m.Revision, m.Drain-minutes*60, m.Drain); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m maintenance) warningContent() (string, error) {
	stamp := func(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }
	var lines []string
	for _, t := range m.resources() {
		lines = append(lines, t.Node+" · "+strings.Join(t.Queues, ", "))
	}
	body := fmt.Sprintf("%s\nDrain %s\n%s — %s\n%s", strings.Join(lines, "\n"), stamp(m.Drain), stamp(m.Start), stamp(m.End), m.Body)
	if len(body) > 16000 {
		return "", errSchedule
	}
	content, _ := json.Marshal(announcementContent{Title: m.Title, Body: body, Level: "warning", Audience: "all", Banner: true})
	return string(content), nil
}

func (s *jobShareStore) endWarning(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM ageui_maintenance_reminders WHERE cluster_id=$1 AND id=$2`, s.cluster, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE ageui_announcements SET finished=TRUE WHERE cluster_id=$1 AND id=$2`, s.cluster, id)
	return err
}

func (s *jobShareStore) finishDrain(ctx context.Context, p adminPlan, owner string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.lockCalendar(ctx, tx); err != nil {
		return err
	}
	if err = singleChange(tx.ExecContext(ctx, `DELETE FROM ageui_drain WHERE cluster_id=$1 AND node=$2 AND run_id=$3`, s.cluster, p.Node, p.DrainID)); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE ageui_maintenance SET state='done',reservation=NULL,changed=$1,actor=$2 WHERE cluster_id=$3 AND id=$4 AND state='active' AND NOT EXISTS (SELECT 1 FROM ageui_drain WHERE cluster_id=$3 AND run_id=$4)`, time.Now().Unix(), owner, s.cluster, p.DrainID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 1 {
		if err = s.endWarning(ctx, tx, p.DrainID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *application) watchMaintenance(parent context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(parent, 4*gridEngineTimeout)
		err := a.startDue(ctx)
		cancel()
		if err != nil && parent.Err() == nil {
			slog.Warn("maintenance_start_failed")
		}
		select {
		case <-parent.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) startDue(ctx context.Context) error {
	s := a.shares
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT content FROM ageui_maintenance WHERE cluster_id=$1 AND state='planned' AND due<=$2 ORDER BY due LIMIT 1`, s.cluster, time.Now().Unix()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var m maintenance
	if err = json.Unmarshal([]byte(raw), &m); err != nil {
		return err
	}
	return a.executeWindow(ctx, m, "planned", "scheduled", m.Owner, "")
}

var (
	errMaintenanceDenied = errors.New("maintenance access revoked")
	errDrainUncertain    = errors.New("check drain status")
)

func (a *application) manageWindow(ctx context.Context, input maintenance, action, actor, token string) error {
	s := a.shares
	var raw, state string
	err := s.db.QueryRowContext(ctx, `SELECT content,state FROM ageui_maintenance WHERE cluster_id=$1 AND id=$2 AND revision=$3`, s.cluster, input.ID, input.Revision).Scan(&raw, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return errSchedule
	}
	if err != nil {
		return err
	}
	var m maintenance
	if err = json.Unmarshal([]byte(raw), &m); err != nil {
		return err
	}
	switch action {
	case "extend":
		if state != "active" || input.End <= max(m.End, time.Now().Unix()) {
			return errSchedule
		}
		m.End = input.End
	case "start":
		if state != "planned" || m.Drain <= time.Now().Unix() {
			return errSchedule
		}
	case "retry":
		if state != "failed" && !(state == "active" && m.RetryPending) {
			return errSchedule
		}
	default:
		return errSchedule
	}
	return a.executeWindow(ctx, m, state, action, actor, token)
}

// A stale request or scheduler snapshot must not overwrite an intervening
// action. Keep the cluster action lock until the external command returns.
func (a *application) executeWindow(ctx context.Context, m maintenance, state, action, actor, token string) error {
	s := a.shares
	scheduled := action == "scheduled"
	unlock, err := a.lockAdminAction(ctx)
	if err != nil {
		return err
	}
	if unlock == nil {
		if scheduled {
			return nil
		}
		return errSchedule
	}
	defer unlock()
	var plans []adminPlan
	if action != "extend" && time.Now().Unix() < m.End {
		nodes, err := a.admin.engine.drainNodes(ctx)
		if err != nil {
			return err
		}
		plans, err = m.plans(nodes)
		if err != nil && !scheduled {
			return errSchedule
		}
	}
	var ac access
	if scheduled {
		ac, err = a.gridAdminAccess(ctx, actor, nil)
	} else {
		ac, err = a.adminAccess(ctx, actor, token, true, nil)
	}
	if err != nil {
		return err
	}
	allowed := ac.roles != 0 && ac.can(adminOpen) && ac.can(nodesRead) && ac.can(queuesRead) && ac.can(nodesManage) && ac.can(adminAnnouncements)
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.lockCalendar(ctx, tx); err != nil {
		return err
	}
	if s.postgres {
		_, blocked, err := blockState(ctx, tx, s.cluster, actor)
		if err != nil {
			return err
		}
		allowed = allowed && !blocked
	}
	now := time.Now().Unix()
	if !scheduled {
		if !allowed {
			return errMaintenanceDenied
		}
		if now >= m.End || action == "start" && now >= m.Drain {
			return errSchedule
		}
		if state != "active" {
			m.Drain = min(m.Drain, now)
			m.Warn = min(m.Warn, now)
			m.Reminders = nil
		}
		if action == "extend" || state != "active" {
			if err = s.checkWindow(ctx, tx, m); err != nil {
				return err
			}
		}
	}
	next := "active"
	combined := adminPlan{Action: "drain"}
	switch {
	case action == "extend":
	// Preserve all Drain recovery records and the original start time.
	case state == "active":
		combined.Targets, err = s.retryTargets(ctx, tx, m.ID, plans)
		if err != nil {
			return err
		}
	case !allowed || now >= m.End || len(plans) == 0:
		next = "failed"
	default:
		combined.Targets, err = s.claimWindow(ctx, tx, m, plans, now)
		if errors.Is(err, errSchedule) && scheduled {
			next = "failed"
		} else if err != nil {
			return err
		}
	}
	if action != "extend" {
		m.RetryPending = next == "active" && len(combined.Targets) > 0
	}
	previous := m.Revision
	m.Revision = rand.Text()
	data, _ := json.Marshal(m)
	err = singleChange(tx.ExecContext(ctx, `UPDATE ageui_maintenance SET state=$1,changed=$2,actor=$3,revision=$4,content=$5,due=$6
 WHERE cluster_id=$7 AND id=$8 AND state=$9 AND revision=$10`, next, now, actor, m.Revision, string(data), m.Drain, s.cluster, m.ID, state, previous))
	if err != nil {
		return err
	}
	if next == "failed" {
		if err = s.endWarning(ctx, tx, m.ID); err != nil {
			return err
		}
	} else if !scheduled && (action == "extend" || state != "active") {
		if err = s.republishWindow(ctx, tx, m, now); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if next != "active" || len(combined.Targets) == 0 {
		return nil
	}
	// Persist uncertainty before qmod. Only a confirmed request may retry.
	if err = a.admin.engine.changeNodeQueues(ctx, combined); err != nil {
		return errDrainUncertain
	}
	previous = m.Revision
	m.Revision = rand.Text()
	m.RetryPending = false
	data, _ = json.Marshal(m)
	done, err := workerTx(ctx, s.db)
	if err != nil {
		return errDrainUncertain
	}
	defer done.Rollback()
	if err = singleChange(done.ExecContext(ctx, `UPDATE ageui_maintenance SET content=$1,revision=$2 WHERE cluster_id=$3 AND id=$4 AND revision=$5 AND state='active'`, string(data), m.Revision, s.cluster, m.ID, previous)); err != nil || done.Commit() != nil {
		return errDrainUncertain
	}
	return nil
}

func (s *jobShareStore) republishWindow(ctx context.Context, tx *sql.Tx, m maintenance, now int64) error {
	content, err := m.warningContent()
	if err != nil {
		return err
	}
	if err = s.endWarning(ctx, tx, m.ID); err != nil {
		return err
	}
	return singleChange(tx.ExecContext(ctx, `UPDATE ageui_announcements SET revision=$1,content=$2,starts=$3,ends=$4,draft=FALSE,finished=FALSE,published=FALSE
 WHERE cluster_id=$5 AND id=$6`, rand.Text(), content, now, m.End, s.cluster, m.ID))
}

// Roll back every reservation if any member is still being serviced.
func (s *jobShareStore) claimWindow(ctx context.Context, tx *sql.Tx, m maintenance, plans []adminPlan, now int64) ([]nodeQueue, error) {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT claim_group"); err != nil {
		return nil, err
	}
	var targets []nodeQueue
	for _, p := range plans {
		names := []string{}
		for _, q := range p.Targets {
			names = append(names, q.Name)
		}
		data, _ := json.Marshal(names)
		err := singleChange(tx.ExecContext(ctx, `INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, s.cluster, p.Node, m.ID, m.Owner, m.Title, now, string(data)))
		if errors.Is(err, errSchedule) {
			if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT claim_group"); rollbackErr != nil {
				return nil, rollbackErr
			}
		}
		if err != nil {
			return nil, err
		}
		targets = append(targets, p.Targets...)
	}
	return targets, nil
}

// Only retry still-enabled instances from the original recovery list. Never
// recreate a released node or reverse an in-progress cancellation.
func (s *jobShareStore) retryTargets(ctx context.Context, tx *sql.Tx, id string, plans []adminPlan) ([]nodeQueue, error) {
	rows, err := tx.QueryContext(ctx, `SELECT node,targets,cancelling FROM ageui_drain WHERE cluster_id=$1 AND run_id=$2`, s.cluster, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	original := map[string][]string{}
	for rows.Next() {
		var node, raw string
		var cancelling bool
		if err = rows.Scan(&node, &raw, &cancelling); err != nil {
			return nil, err
		}
		if cancelling {
			return nil, errSchedule
		}
		var names []string
		if err = json.Unmarshal([]byte(raw), &names); err != nil {
			return nil, err
		}
		original[node] = names
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(original) == 0 {
		return nil, errSchedule
	}
	var targets []nodeQueue
	for _, p := range plans {
		for _, q := range p.Targets {
			if slices.Contains(original[p.Node], q.Name) {
				targets = append(targets, q)
			}
		}
	}
	return targets, nil
}

const maintenanceReminderSchema = `CREATE TABLE IF NOT EXISTS ageui_maintenance_reminders(
 cluster_id TEXT NOT NULL, id TEXT NOT NULL, revision TEXT NOT NULL,
 due BIGINT NOT NULL, drain_at BIGINT NOT NULL, PRIMARY KEY(cluster_id,due,id))`

// A reminder replaces the visible revision. Collapse missed reminders after
// downtime and ignore announcements that were edited or closed independently.
func (s *jobShareStore) publishMaintenanceReminders(ctx context.Context, now int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.revision,MAX(r.due),a.content
 FROM ageui_maintenance_reminders r
 JOIN ageui_maintenance m ON m.cluster_id=r.cluster_id AND m.id=r.id
 JOIN ageui_announcements a ON a.cluster_id=r.cluster_id AND a.id=r.id AND a.revision=r.revision
 WHERE r.cluster_id=$1 AND r.due<=$2 AND r.drain_at>$2 AND m.state='planned'
 AND NOT a.finished AND NOT a.draft AND a.ends>$2
 GROUP BY r.id,r.revision,a.content ORDER BY MAX(r.due) LIMIT 50`, s.cluster, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	type reminder struct {
		id, revision string
		due          int64
		raw          string
	}
	var batch []reminder
	for rows.Next() {
		var r reminder
		if err = rows.Scan(&r.id, &r.revision, &r.due, &r.raw); err != nil {
			return err
		}
		batch = append(batch, r)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, r := range batch {
		if err = s.publishMaintenanceReminder(ctx, r.id, r.revision, r.due, r.raw); err != nil {
			return err
		}
	}
	return nil
}

func (s *jobShareStore) publishMaintenanceReminder(ctx context.Context, id, previous string, due int64, raw string) error {
	var content announcementContent
	if err := json.Unmarshal([]byte(raw), &content); err != nil {
		return err
	}
	content.Reminder = true
	data, err := json.Marshal(content)
	if err != nil {
		return err
	}
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Use the same lock order as cancellation. Consume the deadline, rotate
	// the revision and create unread receipts in a single fenced transaction.
	if err = s.lockCalendar(ctx, tx); err != nil {
		return err
	}
	revision := rand.Text()
	res, err := tx.ExecContext(ctx, `UPDATE ageui_announcements SET revision=$1,content=$2,starts=$3,published=TRUE,everyone=TRUE
 WHERE cluster_id=$4 AND id=$5 AND revision=$6 AND NOT finished AND NOT draft
 AND EXISTS(SELECT 1 FROM ageui_maintenance WHERE cluster_id=$4 AND id=$5 AND state='planned')`,
		revision, string(data), due, s.cluster, id, previous)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil || count == 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ageui_receipts(cluster_id,revision,owner,pending)
 SELECT cluster_id,$2,owner,FALSE FROM ageui_inbox_preferences WHERE cluster_id=$1`, s.cluster, revision); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM ageui_maintenance_reminders WHERE cluster_id=$1 AND id=$2 AND due<=$3`, s.cluster, id, due); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE ageui_maintenance_reminders SET revision=$1 WHERE cluster_id=$2 AND id=$3`, revision, s.cluster, id); err != nil {
		return err
	}
	return tx.Commit()
}
