package main

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	jobsRefreshInterval          = 30 * time.Second
	minGridEngineRefreshInterval = 5 * time.Second
	gridEngineTimeout            = 10 * time.Second
)

type job struct {
	Tasks           string  `json:"tasks,omitempty"`
	ID              int     `json:"id"`
	Name            string  `json:"name"`
	Status          string  `json:"status"`
	Queue           *string `json:"queue"`
	Node            *string `json:"node"`
	Slots           int     `json:"slots"`
	StartTime       string  `json:"start_time,omitempty"`
	StartedAt       int64   `json:"started_at,omitempty"`
	SubmittedAt     int64   `json:"submitted_at,omitempty"`
	SubmissionTime  string  `json:"submission_time,omitempty"`
	OnHold          bool    `json:"on_hold,omitempty"`
	ExecutionAction string  `json:"execution_action,omitempty"`
	OperatorHold    *bool   `json:"operator_hold,omitempty"`
	UserHold        *bool   `json:"user_hold,omitempty"`
	Deleting        bool    `json:"deleting,omitempty"`
}

func (j job) waiting() bool {
	return j.Status == "pending" || j.Status == "held"
}

type jobCache struct {
	mu          sync.RWMutex
	byOwner     map[string][]job
	byQueue     map[string]queueJobStats
	activeCount int
	stale       bool
	query       func(context.Context) (map[string][]job, error)
	refreshDone chan struct{}
	lastRefresh time.Time
	updatedAt   time.Time
	changedAt   time.Time
}

func (c *jobCache) markChanged() {
	c.mu.Lock()
	c.changedAt = time.Now()
	c.mu.Unlock()
}

func (c *jobCache) forOwner(owner string) ([]job, bool, time.Time, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	jobs := c.byOwner[owner]
	if jobs == nil {
		jobs = []job{}
	}
	return jobs, c.stale, c.updatedAt, c.activeCount
}

func (j *job) canReschedule() bool {
	return j.Status == "running" && j.ExecutionAction == "suspend-job" && !j.Deleting && j.Tasks == "" &&
		j.Queue != nil && j.Node != nil && j.StartTime != "" && j.StartedAt > 0
}

type clusterJob struct {
	CanReschedule bool `json:"can_reschedule,omitempty"`
	job
	Owner string `json:"owner"`
}

// Refreshes replace the entire immutable snapshot. Copy only its reference
// under the lock so formatting a large response does not delay a refresh.
func (c *jobCache) list(owner string, all, manageAll bool) (any, bool, time.Time, int) {
	if !all {
		rows, stale, at, count := c.forOwner(owner)
		for _, row := range rows {
			if row.OperatorHold != nil || row.ExecutionAction != "" {
				rows = slices.Clone(rows)
				for i := range rows {
					rows[i].OperatorHold = nil
					rows[i].ExecutionAction = ""
				}
				break
			}
		}
		return rows, stale, at, count
	}
	c.mu.RLock()
	byOwner, stale, at, count := c.byOwner, c.stale, c.updatedAt, c.activeCount
	c.mu.RUnlock()
	owners := make([]string, 0, len(byOwner))
	size := 0
	for user, rows := range byOwner {
		owners = append(owners, user)
		size += len(rows)
	}
	slices.Sort(owners)
	result := make([]clusterJob, 0, size)
	for _, user := range owners {
		for _, row := range byOwner[user] {
			if !manageAll || user == owner {
				row.OperatorHold = nil
				row.ExecutionAction = ""
			}
			if user != owner {
				row.UserHold = nil
			}
			result = append(result, clusterJob{job: row, Owner: user, CanReschedule: row.canReschedule()})
		}
	}
	return result, stale, at, count
}

func (c *jobCache) queueStats() map[string]queueJobStats {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.stale {
		return nil
	}
	return c.byQueue
}

func (c *jobCache) refreshInBackground(ctx context.Context) {
	ticker := time.NewTicker(jobsRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		c.waitForRefresh(ctx)
	}
}

// A manual refresh and the periodic updater share one in-flight query.
// A browser disconnect only cancels its wait, since others may need the result.
func (c *jobCache) waitForRefresh(ctx context.Context) bool {
	c.mu.Lock()
	done := c.refreshDone
	if done == nil {
		done = make(chan struct{})
		c.refreshDone = done
		delay := time.Until(c.lastRefresh.Add(minGridEngineRefreshInterval))
		// Manual refresh survives browser disconnects, but periodic work
		// must stop with the leadership term.
		parent := context.Background()
		if ctx.Value(termKey{}) != nil {
			parent = ctx
		}
		time.AfterFunc(delay, func() { c.refreshWithContext(parent, done) })
	}
	c.mu.Unlock()

	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *jobCache) refreshWithContext(parent context.Context, done chan struct{}) {
	c.mu.Lock()
	started := time.Now()
	c.lastRefresh = started
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(parent, gridEngineTimeout)
	jobs, err := c.query(ctx)
	timedOut := ctx.Err() == context.DeadlineExceeded
	cancel()

	var activeCount int
	var queues map[string]queueJobStats
	if err == nil {
		queues, activeCount = summarizeQueueJobs(jobs)
	}
	c.mu.Lock()
	if parent.Err() != nil {
		c.refreshDone = nil
		close(done)
		c.mu.Unlock()
		return
	}
	if started.Before(c.changedAt) {
		// A mutation completed while this query was in flight. Keep callers
		// waiting for a snapshot taken after that mutation.
		time.AfterFunc(time.Until(started.Add(minGridEngineRefreshInterval)), func() { c.refreshWithContext(parent, done) })
		c.mu.Unlock()
		return
	}
	c.stale = err != nil
	if err == nil {
		c.byOwner = jobs
		c.byQueue = queues
		c.activeCount = activeCount
		c.updatedAt = time.Now()
	}
	c.refreshDone = nil
	close(done)
	c.mu.Unlock()

	duration := float64(time.Since(started)) / float64(time.Millisecond)
	if err != nil {
		slog.Warn("grid_engine_refresh_failed", "error", err, "timeout", timedOut, "duration_ms", duration)
	} else {
		slog.Debug("grid_engine_jobs_refreshed", "duration_ms", duration, "queue_count", len(queues))
	}
}
