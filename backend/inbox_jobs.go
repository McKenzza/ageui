package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

type inboxTransitions struct {
	Held      bool `json:"held"`
	Suspended bool `json:"suspended"`
	Resumed   bool `json:"resumed"`
}

type inboxPreferences struct {
	jobNotifications
	inboxTransitions
	Actions bool `json:"actions"`
}

// Register only actual AgeUI users, never every account in accounting.
func (s *jobShareStore) inboxPreferences(ctx context.Context, owner string) (inboxPreferences, error) {
	var n inboxPreferences
	if err := s.ensureInbox(ctx); err != nil {
		return n, err
	}
	var raw string
	read := func() error {
		return s.db.QueryRowContext(ctx, "SELECT preferences FROM ageui_inbox_preferences WHERE cluster_id=$1 AND owner=$2", s.cluster, owner).Scan(&raw)
	}
	err := read()
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_inbox_preferences(cluster_id,owner,preferences,updated) VALUES($1,$2,'{"failed":true}',$3) ON CONFLICT(cluster_id,owner) DO NOTHING`, s.cluster, owner, time.Now().Unix())
		if err == nil {
			err = read()
		}
	}
	if err != nil {
		return n, err
	}
	err = json.Unmarshal([]byte(raw), &n)
	return n, err
}

func (a *application) saveInboxPreferences(w http.ResponseWriter, r *http.Request, owner string) {
	s := a.shares
	if s == nil {
		http.NotFound(w, r)
		return
	}
	var n *inboxPreferences
	form := r.PostForm
	dec := json.NewDecoder(strings.NewReader(form.Get("inboxNotifications")))
	dec.DisallowUnknownFields()
	if len(form) != 2 || len(form["user"]) != 1 || len(form["inboxNotifications"]) != 1 || dec.Decode(&n) != nil || n == nil || dec.Decode(new(any)) != io.EOF || !n.valid() || n.Language != "" {
		writeError(w, 400, "invalid_profile", "Некорректные настройки уведомлений.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	err := s.ensureInbox(ctx)
	if err == nil {
		data, _ := json.Marshal(n)
		_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_inbox_preferences(cluster_id,owner,preferences,updated) VALUES($1,$2,$3,$4)
 ON CONFLICT(cluster_id,owner) DO UPDATE SET preferences=excluded.preferences,updated=excluded.updated`, s.cluster, owner, string(data), time.Now().Unix())
	}
	if err != nil {
		writeError(w, 503, "profile_unavailable", "Настройки недоступны.")
		return
	}
	w.WriteHeader(204)
}

func (s *jobShareStore) inboxSubscriptions(ctx context.Context) (map[string]subscription, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT owner,preferences,updated FROM ageui_inbox_preferences WHERE cluster_id=$1", s.cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subs := make(map[string]subscription)
	for rows.Next() {
		var owner, raw string
		var updated int64
		if err = rows.Scan(&owner, &raw, &updated); err != nil {
			return nil, err
		}
		var n inboxPreferences
		if json.Unmarshal([]byte(raw), &n) == nil && n.valid() && (n.jobNotifications != (jobNotifications{}) || n.inboxTransitions != (inboxTransitions{})) {
			subs[owner] = subscription{jobNotifications: n.jobNotifications, transitions: n.inboxTransitions, updated: updated}
		}
	}
	return subs, rows.Err()
}

type inboxBatch map[string][]inboxItem

func (b inboxBatch) add(owner string, n jobNotice) {
	kind := n.event
	switch kind {
	case "completed successfully":
		kind = "succeeded"
	case "entered error state (Eqw)":
		kind = "errorState"
	case "waiting for at least":
		kind = "waitMinutes"
	case "running for at least":
		kind = "runMinutes"
	}
	severity := "info"
	if kind == "failed" || kind == "errorState" {
		severity = "error"
	}
	details, _ := json.Marshal(struct {
		Name    string `json:"name"`
		Tasks   string `json:"tasks,omitempty"`
		Exit    int64  `json:"exit,omitempty"`
		Failed  int64  `json:"failed,omitempty"`
		Minutes int    `json:"minutes,omitempty"`
	}{mailLabel(n.name), mailLabel(n.tasks), n.exit, n.failed, n.minutes})
	b[owner] = append(b[owner], inboxItem{Category: "jobs", Kind: kind, Job: int(n.id), Submitted: n.submitted, Severity: severity, Details: details})
}

// The in-app channel owns its checkpoint so turning SMTP on or off cannot
// replay or suppress events. Publish records and progress in one fenced tx.
func (a *application) pollInbox(ctx context.Context, w *notificationWatcher, now time.Time) error {
	s := a.shares
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	subs, err := s.inboxSubscriptions(ctx)
	if err != nil {
		return err
	}
	next := *w
	next.inApp = true
	if !next.initialized {
		err = s.db.QueryRowContext(ctx, "SELECT position,boundary FROM ageui_inbox_checkpoint WHERE cluster_id=$1 AND source=$2", s.cluster, a.accountingFile).Scan(&next.offset, &next.boundary)
		if err == nil {
			next.initialized = true
			next.since = now.Add(-24 * time.Hour).Unix()
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	batch := make(inboxBatch)
	next.activeJobs(a.jobs, subs, now.Unix(), batch)
	completed := make(inboxBatch)
	checkpoint := false
	previous := next
	if err = next.completions(ctx, a.accountingFile, subs, completed); err != nil {
		if !os.IsNotExist(err) && ctx.Err() == nil {
			slog.Warn("inbox_accounting_read_failed")
		}
		next = previous
	} else {
		checkpoint = !previous.initialized || previous.offset != next.offset || previous.boundary != next.boundary
		for owner, items := range completed {
			batch[owner] = append(batch[owner], items...)
		}
	}
	if checkpoint || len(batch) > 0 {
		tx, err := workerTx(ctx, s.db)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for owner, items := range batch {
			for _, item := range items {
				if err = s.insertInbox(ctx, tx, owner, item, now.Unix()); err != nil {
					return err
				}
			}
		}
		if checkpoint {
			_, err = tx.ExecContext(ctx, `INSERT INTO ageui_inbox_checkpoint(cluster_id,source,position,boundary) VALUES($1,$2,$3,$4)
 ON CONFLICT(cluster_id) DO UPDATE SET source=excluded.source,position=excluded.position,boundary=excluded.boundary`, s.cluster, a.accountingFile, next.offset, next.boundary)
			if err != nil {
				return err
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	*w = next
	return nil
}

func (a *application) watchInbox(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var w notificationWatcher
	for {
		if err := a.pollInbox(ctx, &w, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("inbox_poll_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
