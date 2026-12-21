package main

import (
	"context"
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
	since  int64
	file   os.FileInfo
	offset int64
	active map[string]map[int]jobNotifications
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
	if w.file == nil || len(subs) == 0 {
		w.file, w.offset = info, info.Size()
		return nil
	}
	if !os.SameFile(info, w.file) || info.Size() < w.offset {
		w.offset = 0
	}
	w.file = info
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
	subs, err := a.shares.subscriptions(ctx, "")
	if err != nil {
		slog.Warn("notification_preferences_read_failed")
	} else {
		mail := make(jobMail)
		w.activeJobs(a.jobs, subs, time.Now().Unix(), mail)
		if err := w.completions(ctx, a.accountingFile, subs, mail); err != nil && !os.IsNotExist(err) && ctx.Err() == nil {
			slog.Warn("notification_accounting_read_failed")
		}
		for owner, b := range mail {
			if ctx.Err() != nil {
				return
			}
			// Recheck the subscription after potentially slow SMTP deliveries.
			current, err := a.shares.subscriptions(ctx, owner)
			if err != nil || current[owner] != subs[owner] {
				continue
			}
			if err = a.mailer.send(ctx, subs[owner].Address, "AgeUI job notifications", b.message()); err != nil && ctx.Err() == nil {
				slog.Warn("job_notification_send_failed")
			}
		}
	}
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
