package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
)

const drainSchema = `CREATE TABLE IF NOT EXISTS ageui_drain(
 cluster_id TEXT NOT NULL,node TEXT NOT NULL,run_id TEXT NOT NULL,owner TEXT NOT NULL,
 reason TEXT NOT NULL,started BIGINT NOT NULL,targets TEXT NOT NULL,
 cancelling BOOLEAN NOT NULL DEFAULT FALSE,notified BOOLEAN NOT NULL DEFAULT FALSE,
 progress TEXT NOT NULL DEFAULT 'null', PRIMARY KEY(cluster_id,node))`

type drainProgress struct {
	Queues   []string `json:"queues,omitempty"`
	Checked  int64    `json:"checked"`
	Jobs     int      `json:"jobs"`
	Slots    int      `json:"slots"`
	Disabled bool     `json:"disabled"`
}
type nodeDrain struct {
	ID         string         `json:"id"`
	Owner      string         `json:"owner"`
	Reason     string         `json:"reason"`
	Started    int64          `json:"started"`
	Targets    []string       `json:"targets"`
	Cancelling bool           `json:"cancelling"`
	Progress   *drainProgress `json:"progress"`
}

func (s *jobShareStore) drain(ctx context.Context, node string) (*nodeDrain, error) {
	var d nodeDrain
	var targets, progress string
	err := s.db.QueryRowContext(ctx, `SELECT run_id,owner,reason,started,targets,cancelling,progress FROM ageui_drain WHERE cluster_id=$1 AND node=$2`, s.cluster, node).Scan(&d.ID, &d.Owner, &d.Reason, &d.Started, &targets, &d.Cancelling, &progress)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(targets), &d.Targets); err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(progress), &d.Progress)
	return &d, err
}

func (a *application) serveDrain(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	if a.admin == nil || !a.admin.queueChanges || a.shares == nil {
		permissionResult(w, false, nil)
		return
	}
	node := r.URL.Query().Get("node")
	if len(node) > 255 || !complexNamePattern.MatchString(node) {
		writeError(w, 400, "invalid_node", "Некорректный узел.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	if !a.authorizeAdmin(w, r.WithContext(ctx), owner, token, true, nil) {
		return
	}
	d, err := a.shares.drain(ctx, node)
	if err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, d)
}

// Commit intent before qmod. A partial failure leaves a recoverable record.
// Cancellation only touches instances that were enabled at the start.
func (a *application) applyQueues(ctx context.Context, p adminPlan, owner string) error {
	s := a.shares
	switch p.Action {
	case "drain":
		names := make([]string, len(p.Targets))
		for i, q := range p.Targets {
			names[i] = q.Name
		}
		data, err := json.Marshal(names)
		if err != nil {
			return err
		}
		_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_drain(cluster_id,node,run_id,owner,reason,started,targets) VALUES($1,$2,$3,$4,$5,$6,$7)`, s.cluster, p.Node, rand.Text(), owner, p.Reason, time.Now().Unix(), string(data))
		if err != nil {
			return err
		}
	case "cancel-drain":
		res, err := s.db.ExecContext(ctx, `UPDATE ageui_drain SET cancelling=TRUE WHERE cluster_id=$1 AND node=$2 AND run_id=$3`, s.cluster, p.Node, p.DrainID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.New("drain changed")
		}
	}
	if len(p.Targets) > 0 {
		if err := a.admin.engine.changeNodeQueues(ctx, p); err != nil {
			return err
		}
	}
	if p.Action == "cancel-drain" {
		return s.finishDrain(ctx, p, owner)
	}
	return nil
}

func (a *application) watchDrains(parent context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(parent, 2*gridEngineTimeout)
		err := a.refreshDrains(ctx)
		cancel()
		if err != nil && parent.Err() == nil {
			slog.Warn("drain_refresh_failed")
		}
		select {
		case <-parent.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) refreshDrains(ctx context.Context) error {
	s := a.shares
	rows, err := s.db.QueryContext(ctx, `SELECT d.node,d.run_id,d.owner,m.content FROM ageui_drain d
 LEFT JOIN ageui_maintenance m ON m.cluster_id=d.cluster_id AND m.id=d.run_id
 WHERE d.cluster_id=$1 AND NOT d.cancelling`, s.cluster)
	if err != nil {
		return err
	}
	type active struct {
		id, owner string
		queues    []string
	}
	runs := map[string]active{}
	for rows.Next() {
		var node string
		var run active
		var raw sql.NullString
		if err := rows.Scan(&node, &run.id, &run.owner, &raw); err != nil {
			rows.Close()
			return err
		}
		if raw.Valid {
			var m maintenance
			if err := json.Unmarshal([]byte(raw.String), &m); err != nil {
				rows.Close()
				return err
			}
			for _, t := range m.Targets {
				if t.Node == node && t.Partial {
					run.queues = t.Queues
				}
			}
		}
		runs[node] = run
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(runs) == 0 {
		return err
	}
	nodes, err := a.admin.engine.drainNodes(ctx)
	if err != nil {
		return err
	}
	for i, n := range nodes {
		run, ok := runs[n.Name]
		if !ok || len(n.Queues) == 0 || i > 0 && nodes[i-1].Name == n.Name || i+1 < len(nodes) && nodes[i+1].Name == n.Name {
			continue
		}
		progress := drainProgress{Checked: time.Now().Unix(), Jobs: n.JobCount, Disabled: true, Queues: run.queues}
		matched := 0
		for j, q := range n.Queues {
			// Unattributed host jobs remain a conservative barrier. Exclude only
			// jobs explicitly reported under an unselected queue.
			if len(run.queues) > 0 && !slices.Contains(run.queues, q.Name) {
				progress.Jobs -= q.JobCount
				continue
			}
			matched++
			if q.State == nil || q.Used == nil || q.Total == nil || j > 0 && n.Queues[j-1].Name == q.Name {
				progress.Disabled = false
				break
			}
			progress.Slots += *q.Used
			progress.Disabled = progress.Disabled && strings.Contains(*q.State, "d") && !strings.ContainsAny(*q.State, "uE")
		}
		if len(run.queues) > 0 && matched != len(run.queues) {
			progress.Disabled = false
		}
		if err := s.saveProgress(ctx, n.Name, run.id, run.owner, progress); err != nil {
			return err
		}
	}
	return nil
}

// Fence stale leaders and couple the notification to the once-only transition.
func (s *jobShareStore) saveProgress(ctx context.Context, node, id, owner string, p drainProgress) error {
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE ageui_drain SET progress=$1 WHERE cluster_id=$2 AND node=$3 AND run_id=$4 AND NOT cancelling`, string(data), s.cluster, node, id)
	if err != nil {
		return err
	}
	if p.Disabled && p.Jobs == 0 && p.Slots == 0 {
		res, err := tx.ExecContext(ctx, `UPDATE ageui_drain SET notified=TRUE WHERE cluster_id=$1 AND node=$2 AND run_id=$3 AND NOT cancelling AND NOT notified`, s.cluster, node, id)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count == 1 {
			kind := "drain-ready"
			info := map[string]string{"name": node}
			if len(p.Queues) > 0 {
				kind = "queues-ready"
				info["queues"] = strings.Join(p.Queues, ", ")
			}
			details, _ := json.Marshal(info)
			if err = s.insertInbox(ctx, tx, owner, inboxItem{Category: "node", Kind: kind, Severity: "info", Details: details}, p.Checked); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
