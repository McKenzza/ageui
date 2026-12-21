package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

// Bound the message size even when thousands of array tasks finish together.
type notificationBatch struct {
	lines []string
	count int
}
type jobMail map[string]*notificationBatch

func (mail jobMail) add(owner string, id int64, event string) {
	b := mail[owner]
	if b == nil {
		b = &notificationBatch{}
		mail[owner] = b
	}
	b.count++
	if b.count <= 50 {
		b.lines = append(b.lines, fmt.Sprintf("Job #%d: %s", id, event))
	}
}

func (b *notificationBatch) message() string {
	body := strings.Join(b.lines, "\r\n")
	if more := b.count - len(b.lines); more > 0 {
		body += fmt.Sprintf("\r\n... and %d more events.", more)
	}
	return body
}

type notificationWatcher struct {
	since       int64
	initialized bool
	boundary    string
	offset      int64
	active      map[string]map[int]jobNotifications
}

// Only follow new, complete accounting lines. Never walk the archive on import.
func (w *notificationWatcher) completions(ctx context.Context, path string, subs map[string]subscription, mail jobMail) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !w.initialized || len(subs) == 0 || info.Size() < w.offset {
		w.offset = info.Size()
		w.initialized = true
		w.boundary, err = archiveBoundary(f, w.offset)
		return err
	}
	boundary, err := archiveBoundary(f, w.offset)
	if err != nil {
		return err
	}
	// Replaced or rewritten files cannot safely reuse the old offset.
	if boundary != w.boundary {
		w.offset = info.Size()
		w.boundary, err = archiveBoundary(f, w.offset)
		return err
	}
	if info.Size() == w.offset {
		return nil
	}
	w.offset, err = readAccountingRecords(ctx, f, w.offset, info.Size(), func(line []byte, _ int64) {
		j, user, ok := parseAccountingRecord(string(line))
		sub, found := subs[user]
		if !ok || !found || j.Ended < max(w.since, sub.updated) {
			return
		}
		if j.Failed != 0 || j.ExitStatus != 0 {
			if sub.Failed {
				mail.add(user, j.ID, fmt.Sprintf("failed (failed=%d, exit status=%d)", j.Failed, j.ExitStatus))
			}
		} else if sub.Succeeded {
			mail.add(user, j.ID, "completed successfully")
		}
	})
	if err == nil {
		w.boundary, err = archiveBoundary(f, w.offset)
	}
	return err
}

func (w *notificationWatcher) activeJobs(cache *jobCache, subs map[string]subscription, now int64, mail jobMail) {
	next := make(map[string]map[int]jobNotifications)
	for owner, sub := range subs {
		if !sub.Started && !sub.ErrorState && sub.WaitMinutes == 0 && sub.RunMinutes == 0 {
			continue
		}
		jobs, stale, at, _ := cache.forOwner(owner)
		prev := w.active[owner]
		if stale || at.IsZero() {
			next[owner] = prev
			continue
		}
		current := make(map[int]jobNotifications)
		for _, j := range jobs {
			state := current[j.ID]
			state.Started = state.Started || j.Status == "running" || j.Status == "suspended"
			state.ErrorState = state.ErrorState || j.Status == "error"
			if sub.WaitMinutes > 0 && j.Status == "pending" && j.SubmittedAt > 0 && now-j.SubmittedAt >= int64(sub.WaitMinutes)*60 {
				state.WaitMinutes = sub.WaitMinutes
			}
			if sub.RunMinutes > 0 && j.Status == "running" && j.StartedAt > 0 && now-j.StartedAt >= int64(sub.RunMinutes)*60 {
				state.RunMinutes = sub.RunMinutes
			}
			current[j.ID] = state
		}
		for id, state := range current {
			old := prev[id]
			if prev != nil {
				if sub.Started && state.Started && !old.Started {
					mail.add(owner, int64(id), "started")
				}
				if sub.ErrorState && state.ErrorState && !old.ErrorState {
					mail.add(owner, int64(id), "entered error state (Eqw)")
				}
				if state.WaitMinutes > 0 && old.WaitMinutes != state.WaitMinutes {
					mail.add(owner, int64(id), fmt.Sprintf("waiting for at least %d minutes", state.WaitMinutes))
				}
				if state.RunMinutes > 0 && old.RunMinutes != state.RunMinutes {
					mail.add(owner, int64(id), fmt.Sprintf("running for at least %d minutes", state.RunMinutes))
				}
			}
			// A suspension or requeue is not a new job start.
			if jRun := old.RunMinutes; jRun != 0 && state.RunMinutes == 0 && sub.RunMinutes == jRun {
				state.RunMinutes = jRun
			}
			state.Started = state.Started || old.Started
			current[id] = state
		}
		next[owner] = current
	}
	w.active = next
}

func (a *application) pollNotifications(ctx context.Context, w *notificationWatcher) {
	s := a.shares
	subs, err := s.subscriptions(ctx, "")
	if err != nil {
		slog.Warn("notification_preferences_read_failed")
		return
	}
	now := time.Now()
	if !w.initialized {
		err = s.db.QueryRowContext(ctx, "SELECT position,boundary FROM ageui_notification_checkpoint WHERE cluster_id=$1 AND source=$2", s.cluster, a.accountingFile).Scan(&w.offset, &w.boundary)
		if err == nil {
			w.initialized = true
			w.since = now.Add(-24 * time.Hour).Unix()
		} else if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("notification_checkpoint_read_failed")
			return
		}
	}
	// activeJobs builds a fresh map. Publish the new state only after commit.
	next := *w
	mail := make(jobMail)
	next.activeJobs(a.jobs, subs, now.Unix(), mail)
	var checkpoint *notificationWatcher
	completed := make(jobMail)
	if err = next.completions(ctx, a.accountingFile, subs, completed); err != nil {
		if !os.IsNotExist(err) && ctx.Err() == nil {
			slog.Warn("notification_accounting_read_failed")
		}
		next.initialized, next.offset, next.boundary = w.initialized, w.offset, w.boundary
	} else if !w.initialized || next.offset != w.offset || next.boundary != w.boundary {
		checkpoint = &next
		for owner, b := range completed {
			if active := mail[owner]; active != nil {
				active.count += b.count
				active.lines = append(active.lines, b.lines[:min(len(b.lines), 50-len(active.lines))]...)
			} else {
				mail[owner] = b
			}
		}
	}
	if err = s.enqueue(ctx, subs, mail, a.accountingFile, checkpoint, now); err != nil {
		if ctx.Err() == nil {
			slog.Warn("notification_enqueue_failed")
		}
		return
	}
	*w = next
}

func (a *application) watchJobNotifications(ctx context.Context) {
	w := notificationWatcher{since: time.Now().Unix()}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		a.pollNotifications(ctx, &w)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
