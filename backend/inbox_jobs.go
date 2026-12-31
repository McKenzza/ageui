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

// Register only actual AgeUI users, never every account in accounting.
func (s *jobShareStore) inboxPreferences(ctx context.Context, owner string) (jobNotifications, error) {
	var n jobNotifications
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
			_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_receipts(cluster_id,revision,owner,pending)
 SELECT cluster_id,revision,$2,FALSE FROM ageui_announcements WHERE cluster_id=$1 AND published AND everyone AND NOT finished AND ends>$3
 ON CONFLICT(cluster_id,revision,owner) DO NOTHING`, s.cluster, owner, time.Now().Unix())
		}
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
	var n *jobNotifications
	form := r.PostForm
	dec := json.NewDecoder(strings.NewReader(form.Get("inboxNotifications")))
	dec.DisallowUnknownFields()
	if len(form) != 2 || len(form["user"]) != 1 || len(form["inboxNotifications"]) != 1 || dec.Decode(&n) != nil || n == nil || dec.Decode(new(any)) != io.EOF || !n.valid() || n.Language != "" {
		writeError(w, 400, "invalid_profile", "Некорректные настройки уведомлений.")
		return
	}
	if !a.allowServicePreferences(w, r, owner, n.servicePreferences) {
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
		var n jobNotifications
		if json.Unmarshal([]byte(raw), &n) == nil && n.valid() && n != (jobNotifications{Actions: n.Actions}) {
			subs[owner] = subscription{jobNotifications: n, updated: updated}
		}
	}
	return subs, rows.Err()
}

type inboxBatch map[string][]inboxItem

func (b inboxBatch) add(owner string, n jobNotice) {
	b[owner] = append(b[owner], jobInboxItem(n))
}

func jobInboxItem(n jobNotice) inboxItem {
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
		Name    string   `json:"name"`
		Tasks   string   `json:"tasks,omitempty"`
		Exit    int64    `json:"exit,omitempty"`
		Failed  int64    `json:"failed,omitempty"`
		Minutes int      `json:"minutes,omitempty"`
		Node    string   `json:"node,omitempty"`
		Runtime *float64 `json:"runtime,omitempty"`
	}{mailLabel(n.name), mailLabel(n.tasks), n.exit, n.failed, n.minutes, mailLabel(n.node), n.runtime})
	return inboxItem{Category: "jobs", Kind: kind, Job: int(n.id), Submitted: n.submitted, Severity: severity, Details: details, Created: n.ended}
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
	next.store = s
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
			s.notificationMetrics().fail("accounting")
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
		var stats noticeStats
		if checkpoint {
			if err = s.consumeWatches(ctx, tx, &next, now, "", nil, &stats); err != nil {
				return err
			}
		}
		for owner, items := range batch {
			for _, item := range items {
				if item.Created > 0 {
					stats.completions = true
					stats.oldest = max(stats.oldest, now.Unix()-item.Created)
				}
			}
			if err = s.groupJobs(ctx, tx, owner, items, now.Unix(), &stats); err != nil {
				return err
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
		s.notificationMetrics().record(stats)
	}
	next.journalFile.confirm(ctx, "inbox", next.offset, next.boundary)
	next.journalFile = nil
	next.matches = nil
	*w = next
	return nil
}

func (a *application) watchInbox(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	w := notificationWatcher{remote: a.accounting.remote}
	for {
		if err := a.pollInbox(ctx, &w, time.Now()); err != nil {
			if ctx.Err() == nil {
				a.shares.notificationMetrics().fail("poll")
				slog.Warn("inbox_poll_failed")
			}
		} else if m := a.shares.notificationMetrics(); m != nil {
			m.lastPoll.SetToCurrentTime()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
