package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"time"
)

// db remains the interactive pool. SQLite keeps a single handle and its
// original connection limits for all operations.
type historyPools struct {
	workers, stats, reports                  *sql.DB
	statsReplica, pageReplica, reportReplica historyReadPool
}

type historyReadPool struct {
	recovery *standbyRecovery
	db       *sql.DB
	timeout  time.Duration
	metrics  map[string]historyReadMetrics
}

func (a *historyArchive) workerDB() *sql.DB { return cmp.Or(a.pools.workers, a.db) }
func (a *historyArchive) statsDB() *sql.DB  { return cmp.Or(a.pools.stats, a.db) }
func (a *historyArchive) reportDB() *sql.DB { return cmp.Or(a.pools.reports, a.db) }

func (a *historyArchive) openPools(cfg metricsConfig, limits apiConfig) error {
	if !a.postgres {
		return nil
	}
	a.db.SetMaxOpenConns(limits.historyMax)
	a.pools.reportReplica.timeout = limits.reportTimeout
	a.pools.statsReplica.timeout = limits.statsTimeout
	a.pools.pageReplica.timeout = limits.historyTimeout
	for _, p := range []struct {
		db  **sql.DB
		max int
		dsn string
	}{
		{&a.pools.workers, 2, cfg.postgresDSN},
		{&a.pools.stats, limits.statsMax, cfg.postgresDSN},
		{&a.pools.reports, limits.reportMax, cfg.postgresDSN},
		{&a.pools.reportReplica.db, limits.reportMax, cfg.reportDSN},
		{&a.pools.statsReplica.db, limits.statsMax, cfg.historyReadDSN},
		{&a.pools.pageReplica.db, limits.historyMax, cfg.historyReadDSN},
	} {
		if p.dsn == "" {
			continue
		}
		db, err := openDatabase(metricsConfig{driver: "postgres", postgresDSN: p.dsn}, false)
		if err != nil {
			a.closePools()
			return errors.New("invalid PostgreSQL history pool configuration")
		}
		db.SetMaxOpenConns(p.max)
		db.SetConnMaxIdleTime(5 * time.Minute)
		*p.db = db
	}
	for _, pool := range []*historyReadPool{&a.pools.pageReplica, &a.pools.statsReplica, &a.pools.reportReplica} {
		if pool.db != nil {
			pool.recovery = &standbyRecovery{wake: make(chan struct{}, 1)}
		}
	}
	return nil
}

func (a *historyArchive) closePools() {
	for _, db := range []*sql.DB{a.pools.workers, a.pools.stats, a.pools.reports, a.pools.reportReplica.db, a.pools.statsReplica.db, a.pools.pageReplica.db} {
		if db != nil {
			db.Close()
		}
	}
}

// Probe before opening the repeatable-read snapshot. Keep the connection
// pinned so the probe and query cannot land on different standby servers.
func (a *historyArchive) checkedStandby(ctx context.Context, primary, standby *sql.DB) (*sql.Conn, error) {
	if standbyBusy(standby) {
		return nil, errStandbyBusy
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var lsn, boundary, archiveID string
	var committed int64
	if err := primary.QueryRowContext(probe, `SELECT pg_current_wal_insert_lsn()::text,committed,boundary,archive_id
 FROM ageui_history_checkpoint WHERE cluster=$1 AND ready`, a.cluster).Scan(&lsn, &committed, &boundary, &archiveID); err != nil {
		return nil, err
	}
	if probe.Err() != nil {
		return nil, probe.Err()
	}
	conn, err := standby.Conn(probe)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) && standbyBusy(standby) {
			return nil, errStandbyBusy
		}
		return nil, errors.Join(errStandbyUnavailable, err)
	}
	var ready bool
	err = conn.QueryRowContext(probe, `SELECT pg_is_in_recovery() AND COALESCE(pg_last_wal_replay_lsn()>=$1::pg_lsn,false)
 AND EXISTS (SELECT 1 FROM ageui_history_checkpoint WHERE cluster=$2 AND ready AND committed=$3 AND boundary=$4 AND archive_id=$5)`, lsn, a.cluster, committed, boundary, archiveID).Scan(&ready)
	if err != nil || !ready {
		conn.Close()
		if err == nil {
			err = errStandbyLag
		} else if ctx.Err() == nil && (standbyDisconnected(err) || errors.Is(probe.Err(), context.DeadlineExceeded)) {
			err = errors.Join(errStandbyUnavailable, err)
		}
		return nil, err
	}
	return conn, nil
}

func runHistoryReport[T any](ctx context.Context, a *historyArchive, read func(context.Context, *sql.Tx) (T, error)) (T, error) {
	return runHistoryRead(ctx, a, a.reportDB(), a.pools.reportReplica, "report", func(work context.Context, db historyReader) (T, error) {
		tx, err := db.BeginTx(work, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			var zero T
			return zero, err
		}
		defer tx.Rollback()
		return read(work, tx)
	})
}

// Both a primary pool and a pinned standby connection can serve history reads.
// Rollup readiness and the aggregate itself share a repeatable-read transaction.
type historyReader interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Route only cache misses. The caller has already fixed the snapshot on the
// primary. A failed attempt must discard all partial results before retrying.
func cachedStats[T any](ctx context.Context, a *historyArchive, key historyCacheKey, ttl time.Duration, read func(context.Context, historyReader) (T, error)) (T, error) {
	return cachedHistory(ctx, &a.cache, key, ttl, func(work context.Context) (result T, err error) {
		if a.monitor != nil {
			defer a.monitor.observeDB("history_"+key.kind, time.Now(), &err)
		}
		return runHistoryStats(work, a, read)
	})
}

func runHistoryStats[T any](ctx context.Context, a *historyArchive, read func(context.Context, historyReader) (T, error)) (T, error) {
	return runHistoryRead(ctx, a, a.statsDB(), a.pools.statsReplica, "stats", read)
}

// Snapshot validation and query execution use the same physical connection.
// Leave a third of the remaining budget for a single retry on the primary.
func runHistoryRead[T any](ctx context.Context, a *historyArchive, primary *sql.DB, standby historyReadPool, kind string, read func(context.Context, historyReader) (T, error)) (T, error) {
	if standby.db == nil {
		return read(ctx, primary)
	}
	metrics := standby.metrics[kind]
	if !standby.recovery.paused() {
		result, err := tryHistoryStandby(ctx, a, primary, standby, read)
		if err == nil {
			if metrics.reads != nil {
				metrics.reads.Inc()
			}
			return result, nil
		}
		if errors.Is(err, errAnalysisTooLarge) {
			return result, err
		}
		if ctx.Err() == nil && errors.Is(err, errStandbyUnavailable) {
			standby.recovery.pause()
		}
	}
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	if metrics.fallbacks != nil {
		metrics.fallbacks.Inc()
	}
	return read(ctx, primary)
}

func tryHistoryStandby[T any](ctx context.Context, a *historyArchive, primary *sql.DB, standby historyReadPool, read func(context.Context, historyReader) (T, error)) (T, error) {
	budget := standby.timeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline))
	}
	attempt, cancel := context.WithTimeout(ctx, budget-budget/3)
	defer cancel()
	conn, err := a.checkedStandby(attempt, primary, standby.db)
	if err != nil {
		var zero T
		return zero, err
	}
	defer conn.Close()
	result, err := read(attempt, conn)
	if err != nil && attempt.Err() == nil && standbyDisconnected(err) {
		err = errors.Join(errStandbyUnavailable, err)
	}
	return result, err
}
