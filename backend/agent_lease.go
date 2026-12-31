package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// One authoritative, durable primary per cluster and cell. PostgreSQL serializes
// contenders on the same row. Never release early on disconnect or process exit.
const renewCollector = `
INSERT INTO ageui_collector_lease AS l (cluster_id, cell, holder, expires_at)
VALUES ($1,$2,$3,clock_timestamp()+interval '9 seconds')
ON CONFLICT (cluster_id,cell) DO UPDATE
SET holder=excluded.holder, expires_at=clock_timestamp()+interval '9 seconds'
WHERE l.holder=excluded.holder OR l.expires_at <= clock_timestamp()`

const collectorRenewal = 2 * time.Second
const collectorBudget = 6 * time.Second

type collectorLease struct {
	db      *sql.DB
	current atomic.Pointer[agentCollector]
}

func openCollectorLease(mode string) (*collectorLease, error) {
	const key = "AGEUI_COLLECTOR_POSTGRES_DSN"
	dsn := os.Getenv(key)
	// Grid Engine subprocesses inherit the agent's environment.
	if err := os.Unsetenv(key); err != nil {
		return nil, err
	}
	if mode != "coordinated" {
		return nil, nil
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("coordinated collection requires AGEUI_COLLECTOR_POSTGRES_DSN")
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, errors.New("invalid collector PostgreSQL configuration")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	return &collectorLease{db: db}, nil
}

// Go's monotonic clock can pause during machine suspend. PostgreSQL's lease
// uses wall time. Stop on either deadline, including before a delayed renewal.
func leaseRemaining(until time.Time) time.Duration {
	now := time.Now()
	return min(until.Sub(now), until.Round(0).Sub(now))
}

func (c *agentCollector) active() bool {
	if c.ctx.Err() != nil {
		return false
	}
	until := c.until.Load()
	return until == nil || leaseRemaining(*until) > 0
}

func (a *gridAgent) currentCollector() *agentCollector {
	if a.lease == nil {
		return a.collector
	}
	c := a.lease.current.Load()
	if c == nil || !c.active() {
		return nil
	}
	return c
}

func (l *collectorLease) acquire(ctx context.Context, a *gridAgent) (bool, error) {
	result, err := l.db.ExecContext(ctx, renewCollector, a.cluster, a.cell, a.runID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// A new snapshot run prevents conditional reads from matching an earlier
// tenure of the same process. Join the scanner before reusing its file cursor.
func (a *gridAgent) startTerm(parent context.Context, cfg collectorConfig, until time.Time) func() {
	term, cancel := context.WithCancel(parent)
	cfg.mode = "active"
	c := newCollector(term, a, cfg)
	c.run = rand.Text()
	c.until.Store(&until)
	if a.journal != nil {
		a.journal.startWhile(term, c.active)
	}
	a.lease.current.Store(c)
	c.start()
	slog.Info("collector started", "agent", a.id, "cluster", a.cluster)
	return func() {
		a.lease.current.Store(nil)
		cancel()
		if a.journal != nil {
			<-a.journal.done
		}
		slog.Info("collector stopped", "agent", a.id, "cluster", a.cluster)
	}
}

// Keep the watchdog independent of the SQL driver. A late response cannot
// extend the local deadline, even when the server committed the transaction.
func (a *gridAgent) coordinate(ctx context.Context, cfg collectorConfig) {
	type answer struct {
		started time.Time
		won     bool
		err     error
	}
	replies := make(chan answer)
	go func() {
		ticker := time.NewTicker(collectorRenewal)
		defer ticker.Stop()
		for ctx.Err() == nil {
			start := time.Now()
			query, cancel := context.WithTimeout(ctx, collectorRenewal)
			won, err := a.lease.acquire(query, a)
			cancel()
			select {
			case replies <- answer{start, won, err}:
			case <-ctx.Done():
				return
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	var endTerm func()
	var deadline <-chan time.Time
	stop := func() {
		if endTerm != nil {
			endTerm()
			endTerm = nil
		}
		deadline = nil
	}
	defer stop()
	watchdog := time.NewTicker(time.Second)
	defer watchdog.Stop()
	degraded := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-watchdog.C:
			if endTerm != nil && a.currentCollector() == nil {
				stop()
			}
		case <-deadline:
			stop()
		case reply := <-replies:
			if reply.err != nil {
				if !degraded {
					slog.Warn("collector coordinator unavailable", "agent", a.id)
				}
				degraded = true
				continue
			}
			degraded = false
			until := reply.started.Add(collectorBudget)
			if !reply.won {
				stop()
				continue
			}
			if leaseRemaining(until) <= 0 {
				continue
			}
			c := a.currentCollector()
			if c == nil {
				stop()
				if leaseRemaining(until) <= 0 {
					continue
				}
				endTerm = a.startTerm(ctx, cfg, until)
			} else {
				c.until.Store(&until)
			}
			deadline = time.After(leaseRemaining(until))
		}
	}
}
