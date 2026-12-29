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

// A nullable reservation prevents competing schedules for one node, including
// concurrent submissions on different API instances. Terminal rows keep history.
const maintenanceSchema = `CREATE TABLE IF NOT EXISTS ageui_maintenance(
 cluster_id TEXT NOT NULL,id TEXT NOT NULL,revision TEXT NOT NULL,reservation TEXT,
 state TEXT NOT NULL,due BIGINT NOT NULL,content TEXT NOT NULL,changed BIGINT NOT NULL,actor TEXT NOT NULL,
 PRIMARY KEY(cluster_id,id), UNIQUE(cluster_id,reservation))`

type maintenance struct {
	ID       string         `json:"id"`
	Revision string         `json:"revision"`
	Node     string         `json:"node"`
	Queues   []string       `json:"queues"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Warn     int64          `json:"warn"`
	Drain    int64          `json:"drain"`
	Start    int64          `json:"start"`
	End      int64          `json:"end"`
	Owner    string         `json:"owner"`
	State    string         `json:"state,omitempty"`
	Changed  int64          `json:"changed,omitempty"`
	Actor    string         `json:"actor,omitempty"`
	Progress *drainProgress `json:"progress,omitempty"`
}

func (m maintenance) valid(now int64) bool {
	return len(m.Node) <= 255 && complexNamePattern.MatchString(m.Node) && len(m.Queues) > 0 && len(m.Queues) <= 256 &&
		strings.TrimSpace(m.Title) != "" && len(m.Title) <= 256 && !strings.ContainsAny(m.Title, "\r\n\x00") &&
		strings.TrimSpace(m.Body) != "" && len(m.Body) <= 4000 && !strings.ContainsRune(m.Body, 0) &&
		m.Warn > 0 && m.Warn <= m.Drain && now < m.Drain && m.Drain <= m.Start && m.Start < m.End && m.End <= 253402300799
}

func (m maintenance) plan(nodes []nodeStatus) (adminPlan, error) {
	p, err := planForNode(nodes, m.Node)
	if err != nil || len(p.Targets) != len(m.Queues) || len(p.Targets) == 0 {
		return p, errors.New("node changed")
	}
	names := make([]string, len(p.Targets))
	for i, q := range p.Targets {
		names[i] = strings.TrimSuffix(q.Name, "@"+m.Node)
	}
	slices.Sort(names)
	if !slices.Equal(names, m.Queues) {
		return p, errors.New("queues changed")
	}
	p.Action = "drain"
	p.selectQueues(nil, nil, m.Title, 0)
	return p, nil
}

func (a *application) serveMaintenance(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	s := a.shares
	if s == nil || a.admin == nil || !a.admin.queueChanges {
		permissionResult(w, false, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	var ac access
	if !a.authorizeAdmin(w, r.WithContext(ctx), owner, token, true, &ac) || !permissionResult(w, ac.can(adminAnnouncements), nil) {
		return
	}
	if r.Method == "GET" {
		rows, err := s.db.QueryContext(ctx, `SELECT m.content,m.state,m.changed,m.actor,d.progress FROM ageui_maintenance m LEFT JOIN ageui_drain d ON d.cluster_id=m.cluster_id AND d.run_id=m.id WHERE m.cluster_id=$1 ORDER BY (reservation IS NULL),m.due DESC LIMIT 200`, s.cluster)
		if err != nil {
			haUnavailable(w)
			return
		}
		defer rows.Close()
		list := []maintenance{}
		for rows.Next() {
			var raw string
			var progress sql.NullString
			var m maintenance
			var state, actor string
			var changed int64
			if rows.Scan(&raw, &state, &changed, &actor, &progress) != nil || json.Unmarshal([]byte(raw), &m) != nil || progress.Valid && json.Unmarshal([]byte(progress.String), &m.Progress) != nil {
				haUnavailable(w)
				return
			}
			m.State, m.Actor, m.Changed = state, actor, changed
			list = append(list, m)
		}
		if rows.Err() != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, list)
		return
	}
	var in struct {
		maintenance
		Action string `json:"action"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	invalid := func() {
		writeError(w, 400, "invalid_maintenance", "Проверьте параметры обслуживания.")
	}
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || (in.Action != "save" && in.Action != "cancel") || (in.ID == "") != (in.Revision == "") || in.Action == "cancel" && in.ID == "" {
		invalid()
		return
	}
	m := in.maintenance
	m.Owner, m.State, m.Actor, m.Changed, m.Progress = owner, "", "", 0, nil
	conflict := func() {
		writeError(w, 409, "maintenance_conflict", "Проверьте расписание и состояние узла.")
	}
	if in.Action == "save" {
		if !m.valid(time.Now().Unix()) {
			invalid()
			return
		}
		slices.Sort(m.Queues)
		nodes, err := a.admin.engine.drainNodes(ctx)
		if err != nil {
			haUnavailable(w)
			return
		}
		if _, err = m.plan(nodes); err != nil {
			conflict()
			return
		}
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Action = "maintenance." + in.Action
		aw.entry.Object = m.Node
	}
	err := s.schedule(ctx, m, in.Action)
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
	now := time.Now().Unix()
	if m.ID != "" {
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
	m.ID, m.Revision = rand.Text(), rand.Text()
	raw, _ := json.Marshal(m)
	err = singleChange(tx.ExecContext(ctx, `INSERT INTO ageui_maintenance(cluster_id,id,revision,reservation,state,due,content,changed,actor)
 SELECT $1,$2,$3,$4,'planned',$5,$6,$7,$8 WHERE NOT EXISTS (SELECT 1 FROM ageui_drain WHERE cluster_id=$1 AND node=$4) ON CONFLICT DO NOTHING`, s.cluster, m.ID, m.Revision, m.Node, m.Drain, string(raw), now, m.Owner))
	if err != nil {
		return err
	}
	stamp := func(v int64) string { return time.Unix(v, 0).UTC().Format(time.RFC3339) }
	body := fmt.Sprintf("%s · %s\nDrain %s\n%s — %s\n%s", m.Node, strings.Join(m.Queues, ", "), stamp(m.Drain), stamp(m.Start), stamp(m.End), m.Body)
	if len(body) > 16000 {
		return errSchedule
	}
	content, _ := json.Marshal(announcementContent{Title: m.Title, Body: body, Level: "warning", Audience: "all", Banner: true})
	_, err = tx.ExecContext(ctx, `INSERT INTO ageui_announcements(cluster_id,id,revision,content,starts,ends,draft) VALUES($1,$2,$3,$4,$5,$6,FALSE)`, s.cluster, m.ID, m.Revision, string(content), m.Warn, m.End)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *jobShareStore) endWarning(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE ageui_announcements SET finished=TRUE WHERE cluster_id=$1 AND id=$2`, s.cluster, id)
	return err
}

func (s *jobShareStore) finishDrain(ctx context.Context, p adminPlan, owner string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = singleChange(tx.ExecContext(ctx, `DELETE FROM ageui_drain WHERE cluster_id=$1 AND node=$2 AND run_id=$3`, s.cluster, p.Node, p.DrainID)); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE ageui_maintenance SET state='done',reservation=NULL,changed=$1,actor=$2 WHERE cluster_id=$3 AND id=$4 AND reservation=$5`, time.Now().Unix(), owner, s.cluster, p.DrainID, p.Node)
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
	unlock, err := a.lockAdminAction(ctx)
	if err != nil || unlock == nil {
		return err
	}
	defer unlock()
	var p adminPlan
	if time.Now().Unix() < m.End {
		nodes, err := a.admin.engine.drainNodes(ctx)
		if err != nil {
			return err
		}
		candidate, err := m.plan(nodes)
		if err == nil {
			p = candidate
		}
	}
	// Query current roles after the potentially slow node snapshot.
	ac, err := a.gridAdminAccess(ctx, m.Owner, nil)
	if err != nil {
		return err
	}
	allowed := ac.roles != 0 && ac.can(adminOpen) && ac.can(nodesRead) && ac.can(queuesRead) && ac.can(nodesManage) && ac.can(adminAnnouncements)
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.postgres {
		_, blocked, err := blockState(ctx, tx, s.cluster, m.Owner)
		if err != nil {
			return err
		}
		allowed = allowed && !blocked
	}
	now := time.Now().Unix()
	state := "failed"
	if allowed && now < m.End && p.Node != "" {
		names := []string{}
		for _, q := range p.Targets {
			names = append(names, q.Name)
		}
		data, _ := json.Marshal(names)
		res, err := tx.ExecContext(ctx, `INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, s.cluster, m.Node, m.ID, m.Owner, m.Title, now, string(data))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 1 {
			state = "active"
		}
	}
	if err = singleChange(tx.ExecContext(ctx, `UPDATE ageui_maintenance SET state=$1,changed=$2 WHERE cluster_id=$3 AND id=$4 AND state='planned'`, state, now, s.cluster, m.ID)); err != nil {
		return err
	}
	if state == "failed" {
		if err = s.endWarning(ctx, tx, m.ID); err != nil {
			return err
		}
	}
	// Persist the claim and recovery targets before qmod. Never replay an
	// ambiguous external command on leader change or process restart.
	if err = tx.Commit(); err != nil {
		return err
	}
	if state == "active" && len(p.Targets) > 0 {
		return a.admin.engine.changeNodeQueues(ctx, p)
	}
	return nil
}
