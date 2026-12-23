package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

var (
	errStandbyUnavailable = errors.New("history standby unavailable")
	errStandbyBusy        = errors.New("history standby pool busy")
	errStandbyLag         = errors.New("history standby not caught up")
)

func standbyBusy(db *sql.DB) bool {
	s := db.Stats()
	return s.MaxOpenConnections > 0 && s.InUse >= s.MaxOpenConnections
}

// A cancelled statement, recovery conflict or expired request does not mean
// the database has lost connectivity.
func standbyDisconnected(err error) bool {
	var pg *pq.Error
	if errors.As(err, &pg) {
		return pg.Code.Class() == "08" || pg.Code == "57P01" || pg.Code == "57P02" || pg.Code == "57P03"
	}
	var network net.Error
	return errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		(errors.As(err, &network) && !errors.Is(err, context.DeadlineExceeded))
}

// A single worker per configured pool sleeps until the first connection
// failure. Users never wait for the recovery probe.
type standbyRecovery struct {
	offline atomic.Bool
	wake    chan struct{}
}

func (r *standbyRecovery) paused() bool { return r != nil && r.offline.Load() }

func (r *standbyRecovery) pause() {
	if r != nil && r.offline.CompareAndSwap(false, true) {
		r.wake <- struct{}{}
	}
}

func (r *standbyRecovery) watch(ctx context.Context, retry time.Duration, check func(context.Context) bool) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
			if check(ctx) {
				r.offline.Store(false)
				break
			}
		}
	}
}

// Recovery belongs to each API process, independent of HA leadership.
func (a *historyArchive) startStandbyRecovery(ctx context.Context, retry time.Duration) {
	start := func(pool *historyReadPool, primary *sql.DB) {
		if pool.db == nil {
			return
		}
		go pool.recovery.watch(ctx, retry, func(work context.Context) bool {
			conn, err := a.checkedStandby(work, primary, pool.db)
			if err != nil {
				return false
			}
			conn.Close()
			return true
		})
	}
	start(&a.pools.pageReplica, a.db)
	start(&a.pools.statsReplica, a.statsDB())
	start(&a.pools.reportReplica, a.reportDB())
}
