package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const batchSchema = `CREATE TABLE IF NOT EXISTS ageui_batch(
 cluster_id TEXT NOT NULL,username TEXT NOT NULL,id TEXT NOT NULL,started BIGINT NOT NULL,
 report TEXT NOT NULL,PRIMARY KEY(cluster_id,username,id))`
const batchIndex = `CREATE INDEX IF NOT EXISTS ageui_batch_history ON ageui_batch(cluster_id,username,started)`
const batchTimeout = 5 * time.Minute

type batchSpec struct {
	Scope  string   `json:"scope,omitempty"`
	Action string   `json:"action"`
	Nodes  []string `json:"nodes"`
	Queue  string   `json:"queue,omitempty"`
	Slots  int      `json:"slots,omitempty"`
	Reason string   `json:"reason,omitempty"`
}
type batchItem struct {
	adminPlan
	Status string      `json:"status"`
	Jobs   int         `json:"jobs"`
	Tasks  []queueTask `json:"-"`
}
type batchPreview struct {
	batchSpec
	Items    []batchItem `json:"items"`
	Capacity int         `json:"capacity"`
	Affected int         `json:"affected"`
}
type batchReport struct {
	batchSpec
	ID       string            `json:"id"`
	Started  int64             `json:"started"`
	Finished bool              `json:"finished"`
	Results  map[string]string `json:"results"`
}

// Only the digest includes private job identities. Reports never store them.
func (p batchPreview) digest() [32]byte {
	jobs := make([][]queueTask, len(p.Items))
	for i, item := range p.Items {
		jobs[i] = item.Tasks
	}
	data, _ := json.Marshal(struct {
		Spec  batchSpec
		Items []batchItem
		Jobs  [][]queueTask
	}{p.batchSpec, p.Items, jobs})
	return sha256.Sum256(data)
}

func (a *application) batchPlan(ctx context.Context, s batchSpec, host string) (batchPreview, error) {
	p := batchPreview{batchSpec: s}
	nodes, err := a.admin.engine.nodesWithJobs(ctx, host)
	if err != nil {
		return p, err
	}
	var draining map[string]bool
	if s.Scope == "queue" {
		// Derive the entire membership again at confirmation. Never pass a
		// queue wildcard to qmod, even if every instance is eligible.
		seen := map[string]bool{}
		for _, node := range nodes {
			for _, q := range node.Queues {
				if q.Name != s.Queue {
					continue
				}
				if seen[node.Name] || len(node.Name) > 255 || !complexNamePattern.MatchString(node.Name) {
					return p, errors.New("invalid queue membership")
				}
				seen[node.Name] = true
				p.Nodes = append(p.Nodes, node.Name)
			}
		}
		if len(p.Nodes) == 0 {
			return p, errNoQueueInstances
		}
		if len(p.Nodes) > 1024 {
			return p, errQueueTooLarge
		}
		slices.Sort(p.Nodes)
		if a.shares != nil {
			draining, err = a.shares.drainingQueueHosts(ctx, seen)
			if err != nil {
				return p, err
			}
		}
	}
	index := map[string][]nodeStatus{}
	for _, node := range nodes {
		index[node.Name] = append(index[node.Name], node)
		for _, q := range node.Queues {
			if q.Total != nil {
				p.Capacity += *q.Total
			}
		}
	}
	var all adminPlan
	byName := map[string]int{}
	for _, name := range p.Nodes {
		item := batchItem{Status: "batchReady"}
		if matches := index[name]; len(matches) == 1 {
			item.Jobs = matches[0].JobCount
		}
		item.adminPlan, err = planForNode(index[name], name)
		item.Action = s.Action
		if err != nil || len(item.Targets) == 0 {
			item.Status = "batchMissing"
		} else if draining[name] {
			item.Status = "batchDrainConflict"
		} else {
			var d *nodeDrain
			if a.shares != nil && s.Scope != "queue" {
				d, err = a.shares.drain(ctx, name)
				if err != nil {
					return p, err
				}
			}
			if problem := item.selectQueues(d, []string{s.Queue}, s.Reason, s.Slots); problem != "" {
				item.Status = problem
			}
		}
		if item.Status != "batchReady" {
			item.Targets = nil
		} else {
			for _, q := range item.Targets {
				byName[q.Name] = len(p.Items)
				p.Affected += *q.Total
				all.Targets = append(all.Targets, q)
			}
		}
		p.Items = append(p.Items, item)
	}
	if s.Scope != "" {
		size := 0
		for _, q := range all.Targets {
			size += len(q.Name) + 1
		}
		if size > 65536 {
			return p, errQueueTooLarge
		}
	}
	if len(all.Targets) > 1024 {
		return p, errors.New("batch too large")
	}
	if len(all.Targets) > 0 && (s.Action == "suspend-queues" || s.Action == "resume-queues") {
		tasks, e := a.admin.engine.queueTasks(ctx, all)
		if e != nil {
			return p, e
		}
		for _, task := range tasks {
			i := byName[task.Instance]
			p.Items[i].Tasks = append(p.Items[i].Tasks, task)
		}
		for i := range p.Items {
			p.Items[i].Jobs = len(p.Items[i].Tasks)
		}
	}
	return p, nil
}

func (a *application) serveBatch(w http.ResponseWriter, r *http.Request, owner, token string, key [32]byte, s batchSpec) {
	ctx := r.Context()
	aw, ok := w.(*auditWriter)
	if !ok {
		haUnavailable(w)
		return
	}
	aw.entry.Action = "batch.preview"
	aw.entry.Object = s.Action
	aw.entry.Before = strconv.Itoa(len(s.Nodes))
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Повторите предварительную проверку.")
	}
	var prior []byte
	confirm := r.URL.Path == adminConfirmPath
	if confirm {
		aw.entry.Action = "batch.confirm"
		var err error
		prior, err = a.consumeAdminPreview(ctx, key, sha256.Sum256([]byte(r.PostForm.Get("confirmation"))))
		if err != nil {
			haUnavailable(w)
			return
		}
		if prior == nil {
			conflict()
			return
		}
	}
	authorize := func() bool {
		var ac access
		return a.authorizeAdmin(w, r, owner, token, true, &ac) && permissionResult(w, s.Action != "set-queue-slots" || ac.roles&managerMask != 0, nil)
	}
	if !authorize() {
		return
	}
	p, err := a.batchPlan(ctx, s, "")
	if err != nil {
		writeError(w, 503, "admin_snapshot_unavailable", "Состояние узлов недоступно.")
		return
	}
	digest := p.digest()
	if !authorize() {
		return
	}
	report := batchReport{batchSpec: s, ID: rand.Text(), Started: time.Now().Unix(), Results: map[string]string{}}
	ready := 0
	for _, item := range p.Items {
		report.Results[item.Node] = item.Status
		if item.Status == "batchReady" {
			ready++
		}
	}
	if !confirm {
		// Supersede an earlier preview even when all requested nodes are ineligible.
		ticket := rand.Text()
		if ready == 0 {
			ticket = ""
		}

		if err := a.saveAdminPreview(ctx, key, adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: digest, expires: time.Now().Add(adminConfirmationTTL)}); err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, struct {
			batchPreview
			Confirmation string `json:"confirmation"`
		}{p, ticket})
		return
	}
	if ready == 0 || !bytes.Equal(prior, digest[:]) {
		conflict()
		return
	}
	// The worker owns the same cluster lock as single-node confirmations.
	// Its deadline and lock must outlive the HTTP response.
	run, cancel := context.WithTimeout(context.Background(), batchTimeout)
	unlock, err := a.lockAdminAction(run)
	if err != nil || unlock == nil {
		cancel()
		if err != nil {
			haUnavailable(w)
		} else {
			conflict()
		}
		return
	}
	if err = a.shares.saveBatch(ctx, owner, report); err != nil {
		unlock()
		cancel()
		haUnavailable(w)
		return
	}
	aw.entry.Object = report.ID
	aw.entry.After = s.Action
	entry := aw.entry
	writeJSON(w, 202, report)
	go func() {
		defer cancel()
		defer unlock()
		a.runBatch(context.WithValue(run, auditContextKey{}, entry.RequestID), entry, token, p, report)
	}()
}

func (s *jobShareStore) saveBatch(ctx context.Context, owner string, r batchReport) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_batch(cluster_id,username,id,started,report) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(cluster_id,username,id) DO UPDATE SET report=excluded.report`, s.cluster, owner, r.ID, r.Started, string(data))
	return err
}

func (a *application) runBatch(ctx context.Context, entry auditEntry, token string, p batchPreview, r batchReport) {
	for _, item := range p.Items {
		if item.Status != "batchReady" {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		e := entry
		e.Time = time.Now().Unix()
		e.Action = p.Action + ".confirm"
		e.Object = item.Node
		e.Before = p.Queue
		if p.Queue == "" {
			names := make([]string, 0, len(item.Targets))
			for _, q := range item.Targets {
				names = append(names, strings.TrimSuffix(q.Name, "@"+item.Node))
			}
			e.Before = strings.Join(names, ", ")
		}
		e.After = ""
		e.Reason = item.Reason
		if item.Slots > 0 {
			e.Object = item.Targets[0].Name
			e.Before = strconv.Itoa(*item.Targets[0].Total)
			e.After = strconv.Itoa(item.Slots)
		}
		one := p.batchSpec
		one.Nodes = []string{item.Node}
		expected := batchPreview{batchSpec: one, Items: []batchItem{item}}
		current, err := a.batchPlan(ctx, one, item.Node)
		status := "adminChanged"
		e.Result = "denied"
		if err != nil {
			status = "nodeSnapshotUnavailable"
			e.Result = "failed"
		} else if current.digest() == expected.digest() {
			ac, err := a.adminAccess(ctx, e.User, token, true, &e)
			if err != nil || ac.roles == 0 || item.Slots > 0 && ac.roles&managerMask == 0 {
				status = "accessDenied"
			} else if a.applyQueues(ctx, item.adminPlan, e.User) != nil {
				status = "adminUncertain"
				e.Result = "failed"
			} else {
				status = "auditSuccess"
				e.Result = "success"
			}
		}
		r.Results[item.Node] = status
		a.shares.recordAudit(ctx, &auditWriter{entry: e})
		if err := a.shares.saveBatch(ctx, e.User, r); err != nil {
			slog.Error("admin_batch_progress_failed", "id", r.ID)
			return
		}
	}
	r.Finished = true
	if err := a.shares.saveBatch(ctx, entry.User, r); err != nil {
		slog.Error("admin_batch_finish_failed", "id", r.ID)
	}
}

func (a *application) serveBatchHistory(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	jobs := r.URL.RawQuery == "scope=jobs"
	if a.admin == nil || (!jobs && !a.admin.queueChanges) || (jobs && (a.admin.engine == nil || !a.admin.engine.adminJobActions)) || a.shares == nil || a.auditDays <= 0 {
		permissionResult(w, false, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	var ac access
	if !a.authorizeAdmin(w, r.WithContext(ctx), owner, token, !jobs, &ac) || (jobs && !permissionResult(w, ac.can(jobsManageAll), nil)) {
		return
	}
	rows, err := a.shares.db.QueryContext(ctx, `SELECT report FROM ageui_batch WHERE cluster_id=$1 AND username=$2 AND started>=$3 AND (id LIKE 'job-%')=$4 ORDER BY started DESC,id DESC LIMIT 20`, a.shares.cluster, owner, auditCutoff(a.auditDays), jobs)
	if err != nil {
		haUnavailable(w)
		return
	}
	defer rows.Close()
	reports := []batchReport{}
	for rows.Next() {
		var data string
		var report batchReport
		if rows.Scan(&data) != nil || json.Unmarshal([]byte(data), &report) != nil {
			haUnavailable(w)
			return
		}
		if !report.Finished && time.Since(time.Unix(report.Started, 0)) > batchTimeout+time.Second {
			report.Finished = true
			for node, status := range report.Results {
				if status == "batchReady" {
					report.Results[node] = "adminUncertain"
					if jobs {
						report.Results[node] = "jobBatchUncertain"
					}
				}
			}
		}
		reports = append(reports, report)
	}
	if rows.Err() != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, reports)
}
