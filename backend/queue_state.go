package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"
)

var errNoQueueInstances = errors.New("no queue instances")
var errQueueTooLarge = errors.New("queue target list too large")

// A queue-wide state change needs only the presence of a drain record.
// Read the cluster once instead of looking up each node separately.
func (s *jobShareStore) drainingQueueHosts(ctx context.Context, members map[string]bool) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT node FROM ageui_drain WHERE cluster_id=$1", s.cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var node string
		if err := rows.Scan(&node); err != nil {
			return nil, err
		}
		if members[node] {
			result[node] = true
		}
	}
	return result, rows.Err()
}

// Queue-card actions use one exact qmod invocation under the single-action
// lock. The preview includes skipped instances and binds them to the ticket.
func (a *application) serveQueueState(w http.ResponseWriter, r *http.Request, owner string, key [32]byte, prior []byte, s batchSpec, authorize func() bool) {
	ctx := r.Context()
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Object = s.Queue
		if s.Scope == "instance" {
			aw.entry.Object += "@" + s.Nodes[0]
		}
		aw.entry.Before = ""
	}
	p, err := a.batchPlan(ctx, s, "")
	if errors.Is(err, errNoQueueInstances) {
		if prior != nil {
			writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
		} else {
			writeError(w, 404, "queue_not_found", "Нет экземпляров очереди.")
		}
		return
	}
	if errors.Is(err, errQueueTooLarge) {
		writeError(w, 413, "queue_selection_too_large", "Слишком много экземпляров очереди.")
		return
	}
	if err != nil {
		writeError(w, 503, "admin_snapshot_unavailable", "Состояние очереди недоступно.")
		return
	}
	var names []string
	plan := adminPlan{Action: s.Action}
	for _, item := range p.Items {
		if item.Status != "batchReady" {
			continue
		}
		for _, q := range item.Targets {
			names = append(names, q.Name)
			plan.Targets = append(plan.Targets, q)
		}
	}
	targets := strings.Join(names, ",")

	if !authorize() {
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Before = targets
	}
	digest := p.digest()
	if r.URL.Path == adminConfirmPath {
		if len(names) == 0 || !bytes.Equal(prior, digest[:]) {
			writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
			return
		}
		err = a.admin.engine.changeNodeQueues(ctx, plan)
		if err != nil {
			a.limits.securityLog(r).WarnContext(ctx, "admin_queue_change", "cluster", a.clusterID, "user", owner, "action", s.Action, "queue", s.Queue, "targets", len(names), "result", "failed")
			writeError(w, 502, "admin_queue_change_failed", "Проверьте состояние очередей перед повторной попыткой.")
			return
		}
		a.limits.securityLog(r).InfoContext(ctx, "admin_queue_change", "cluster", a.clusterID, "user", owner, "action", s.Action, "queue", s.Queue, "targets", len(names), "result", "submitted")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ticket := rand.Text()
	if len(names) == 0 {
		ticket = ""
	}
	c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: digest, expires: time.Now().Add(adminConfirmationTTL)}
	if err := a.saveAdminPreview(ctx, key, c); err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, struct {
		batchPreview
		Confirmation string `json:"confirmation"`
		Expires      int64  `json:"expires"`
	}{p, ticket, c.expires.Unix()})
}
