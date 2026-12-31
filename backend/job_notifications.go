package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"time"
)

type noticeSink interface{ add(string, jobNotice) }
type observedJob struct {
	jobNotifications
	held, suspended bool
	submitted       int64
}
type notificationWatcher struct {
	remote      *agentClient
	journalFile *agentFile
	store       *jobShareStore
	matches     map[jobShareKey]watchedJob
	inApp       bool
	arrays      map[arrayKey]*arrayUpdate
	since       int64
	initialized bool
	boundary    string
	offset      int64
	active      map[string]map[int]observedJob
}

// Only follow new, complete accounting lines. Never walk the archive on import.
func (w *notificationWatcher) completions(ctx context.Context, path string, subs map[string]subscription, mail noticeSink) error {
	f, err := w.remote.open(ctx, path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w.journalFile, _ = f.(*agentFile)
	w.matches = nil
	// Freeze the read boundary before fetching subscriptions. A new watch
	// committed after this query will be visible before the next range.
	var watches map[jobShareKey]watchedJob
	if w.store != nil && (!w.initialized || info.Size() != w.offset) {
		watches, err = w.store.jobWatches(ctx, w.inApp)
		if err != nil {
			return err
		}
	}
	if !w.initialized && len(watches) > 0 {
		w.offset = info.Size()
		for _, watch := range watches {
			w.offset = min(w.offset, watch.position)
		}
		w.boundary, err = archiveBoundary(f, w.offset)
		if err != nil {
			return err
		}
		w.initialized = true
	}
	// A remote checkpoint may belong to a different agent. Never skip
	// unprocessed bytes on a shorter or divergent fallback source.
	skipRange := info.Size() > w.offset && len(subs) == 0 && len(watches) == 0
	if w.initialized && info.Size() >= w.offset && (!skipRange || w.remote != nil) {
		boundary, err := archiveBoundary(f, w.offset)
		if err != nil {
			return err
		}
		if boundary != w.boundary {
			if w.remote != nil {
				return errors.New("remote accounting checkpoint mismatch")
			}
			skipRange = true
		}
	}
	if w.initialized && info.Size() < w.offset && w.remote != nil {
		return errors.New("remote accounting checkpoint unavailable")
	}
	if !w.initialized || skipRange || info.Size() < w.offset {
		w.offset = info.Size()
		w.initialized = true
		w.boundary, err = archiveBoundary(f, w.offset)
		return err
	}
	if info.Size() == w.offset {
		return nil
	}
	// Bound per-poll array aggregation when catching up after downtime.
	start := w.offset
	limit := int64(16 << 20)
	if w.inApp {
		// In-app events are inserted individually, so bound the write transaction.
		limit = maxAccountingRecord + 1
	}
	end := min(info.Size(), start+limit)
	w.offset, err = readAccountingRecords(ctx, f, w.offset, end, func(line []byte, position int64) {
		lineText := string(line)
		j, user, ok := parseAccountingRecord(lineText)
		if ok && len(watches) > 0 {
			key := jobShareKey{user, j.ID, j.Submitted}
			if watch, exists := watches[key]; exists && position >= watch.position {
				cols := extendedAccountingFields(lineText)
				if task := accountingTask(cols); task == nil || *task == 0 {
					if w.matches == nil {
						w.matches = map[jobShareKey]watchedJob{}
					}
					if _, seen := w.matches[key]; !seen {
						watch.notice = completedNotice(j, cols)
						w.matches[key] = watch
					}
					return
				}
			}
		}
		sub, found := subs[user]
		if !ok || !found || (!sub.Succeeded && !sub.Failed) || j.Ended < max(w.since, sub.updated) {
			return
		}
		if w.inApp {
			failed := j.Failed != 0 || j.ExitStatus != 0
			if (failed && !sub.Failed) || (!failed && !sub.Succeeded) {
				return
			}
			n := jobNotice{id: j.ID, submitted: j.Submitted, name: j.Name, event: "completed successfully", failed: j.Failed, exit: j.ExitStatus}
			if failed {
				n.event = "failed"
			}
			if task := accountingTask(extendedAccountingFields(lineText)); task != nil && *task > 0 {
				n.tasks = strconv.FormatInt(*task, 10)
			}
			mail.add(user, n)
			return
		}
		cols := extendedAccountingFields(lineText)
		n := completedNotice(j, cols)
		if task := accountingTask(cols); task != nil && *task > 0 {
			if w.arrays == nil {
				w.arrays = make(map[arrayKey]*arrayUpdate)
			}
			key := arrayKey{user, j.key()}
			if w.arrays[key] == nil {
				w.arrays[key] = &arrayUpdate{}
			}
			w.arrays[key].record(*task, n, submittedRange(extendedAccountingValue(cols, 51)))
			return
		}
		if (n.event == "failed" && sub.Failed) || (n.event != "failed" && sub.Succeeded) {
			mail.add(user, n)
		}
	})
	if err == nil {
		if end < info.Size() && w.offset == start {
			w.offset = end
		}
		w.boundary, err = archiveBoundary(f, w.offset)
	}
	return err
}

func (w *notificationWatcher) activeJobs(cache *jobCache, subs map[string]subscription, now int64, mail noticeSink) {
	next := make(map[string]map[int]observedJob)
	for owner, sub := range subs {
		if !sub.Held && !sub.Suspended && !sub.Resumed && !sub.Started && !sub.ErrorState && sub.WaitMinutes == 0 && sub.RunMinutes == 0 {
			continue
		}
		jobs, stale, at, _ := cache.forOwner(owner)
		prev := w.active[owner]
		if stale || at.IsZero() {
			next[owner] = prev
			continue
		}
		current := make(map[int]observedJob)
		type sampleKey struct {
			id     int
			status string
		}
		samples := make(map[sampleKey]*job)
		for i := range jobs {
			j := &jobs[i]
			key := sampleKey{j.ID, j.Status}
			if old := samples[key]; old == nil || j.StartedAt < old.StartedAt {
				samples[key] = j
			}
			state := current[j.ID]
			state.submitted = j.SubmittedAt
			state.held = state.held || j.Status == "held"
			state.suspended = state.suspended || j.Status == "suspended"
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
			if old.submitted != state.submitted {
				old = observedJob{}
			}
			if prev != nil {
				if sub.Held && state.held && !old.held {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "held"}], "held", 0))
				}
				if sub.Suspended && state.suspended && !old.suspended {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "suspended"}], "suspended", 0))
				}
				if sub.Resumed && old.suspended && !state.suspended && samples[sampleKey{id, "running"}] != nil {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "running"}], "resumed", 0))
				}
				if sub.Started && state.Started && !old.Started {
					j := samples[sampleKey{id, "running"}]
					if j == nil {
						j = samples[sampleKey{id, "suspended"}]
					}
					mail.add(owner, activeNotice(*j, "started", 0))
				}
				if sub.ErrorState && state.ErrorState && !old.ErrorState {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "error"}], "entered error state (Eqw)", 0))
				}
				if state.WaitMinutes > 0 && old.WaitMinutes != state.WaitMinutes {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "pending"}], "waiting for at least", state.WaitMinutes))
				}
				if state.RunMinutes > 0 && old.RunMinutes != state.RunMinutes {
					mail.add(owner, activeNotice(*samples[sampleKey{id, "running"}], "running for at least", state.RunMinutes))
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
		a.emailDBError("notification_preferences_read_failed")
		return
	}
	now := time.Now()
	if !w.initialized {
		err = s.db.QueryRowContext(ctx, "SELECT position,boundary FROM ageui_notification_checkpoint WHERE cluster_id=$1 AND source=$2", s.cluster, a.accountingFile).Scan(&w.offset, &w.boundary)
		if err == nil {
			w.initialized = true
			w.since = now.Add(-24 * time.Hour).Unix()
		} else if !errors.Is(err, sql.ErrNoRows) {
			a.emailDBError("notification_checkpoint_read_failed")
			return
		}
	}
	// activeJobs builds a fresh map. Publish the new state only after commit.
	next := *w
	next.store = s
	mail := make(jobMail)
	next.activeJobs(a.jobs, subs, now.Unix(), mail)
	var checkpoint *notificationWatcher
	completed := make(jobMail)
	if err = next.completions(ctx, a.accountingFile, subs, completed); err != nil {
		if !os.IsNotExist(err) && ctx.Err() == nil {
			slog.Warn("notification_accounting_read_failed")
		}
		next.journalFile = nil
		next.initialized, next.offset, next.boundary = w.initialized, w.offset, w.boundary
	} else if !w.initialized || next.offset != w.offset || next.boundary != w.boundary {
		checkpoint = &next
		for owner, b := range completed {
			if active := mail[owner]; active != nil {
				active.count += b.count
				active.events = append(active.events, b.events[:min(len(b.events), maxNotices-len(active.events))]...)
			} else {
				mail[owner] = b
			}
		}
	}
	if err = s.enqueue(ctx, subs, mail, a.accountingFile, checkpoint, now, a.origin); err != nil {
		if ctx.Err() == nil {
			a.emailDBError("notification_enqueue_failed")
		}
		return
	}
	next.journalFile.confirm(ctx, "mail", next.offset, next.boundary)
	next.journalFile = nil
	next.arrays = nil
	next.matches = nil
	*w = next
}

func (a *application) watchJobNotifications(ctx context.Context) {
	w := notificationWatcher{remote: a.accounting.remote, since: time.Now().Unix()}
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		a.pollNotifications(ctx, &w)
		select {
		case <-ctx.Done():
			return
		case <-cleanup.C:
			if _, err := workerExec(ctx, a.shares.db, "DELETE FROM ageui_notification_arrays WHERE cluster_id=$1 AND updated<$2", a.shares.cluster, time.Now().AddDate(0, 0, -90).Unix()); err != nil && ctx.Err() == nil {
				a.emailDBError("notification_array_cleanup_failed")
			}
		case <-ticker.C:
		}
	}
}
