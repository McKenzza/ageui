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
	workers, stats, reports, replica *sql.DB
}

func (a *historyArchive) workerDB() *sql.DB { return cmp.Or(a.pools.workers, a.db) }
func (a *historyArchive) statsDB() *sql.DB  { return cmp.Or(a.pools.stats, a.db) }
func (a *historyArchive) reportDB() *sql.DB { return cmp.Or(a.pools.reports, a.db) }

func (a *historyArchive) openPools(cfg metricsConfig, limits apiConfig) error {
	if !a.postgres {
		return nil
	}
	a.db.SetMaxOpenConns(limits.historyMax)
	for _, p := range []struct {
		db  **sql.DB
		max int
		dsn string
	}{
		{&a.pools.workers, 2, cfg.postgresDSN},
		{&a.pools.stats, limits.statsMax, cfg.postgresDSN},
		{&a.pools.reports, limits.reportMax, cfg.postgresDSN},
		{&a.pools.replica, limits.reportMax, cfg.reportDSN},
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
	return nil
}

func (a *historyArchive) closePools() {
	for _, db := range []*sql.DB{a.pools.workers, a.pools.stats, a.pools.reports, a.pools.replica} {
		if db != nil {
			db.Close()
		}
	}
}

// Probe before opening the repeatable-read snapshot. Keep the connection
// pinned so the probe and query cannot land on different standby servers.
func (a *historyArchive) standbyConn(ctx context.Context) (*sql.Conn, error) {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var lsn, boundary string
	var committed int64
	if err := a.pools.reports.QueryRowContext(probe, `SELECT pg_current_wal_insert_lsn()::text,committed,boundary
 FROM ageui_history_checkpoint WHERE cluster=$1 AND ready`, a.cluster).Scan(&lsn, &committed, &boundary); err != nil {
		return nil, err
	}
	conn, err := a.pools.replica.Conn(probe)
	if err != nil {
		return nil, err
	}
	var ready bool
	err = conn.QueryRowContext(probe, `SELECT pg_is_in_recovery() AND COALESCE(pg_last_wal_replay_lsn()>=$1::pg_lsn,false)
 AND EXISTS (SELECT 1 FROM ageui_history_checkpoint WHERE cluster=$2 AND ready AND committed=$3 AND boundary=$4)`, lsn, a.cluster, committed, boundary).Scan(&ready)
	if err != nil || !ready {
		conn.Close()
		if err == nil {
			err = errors.New("report standby not caught up")
		}
		return nil, err
	}
	return conn, nil
}

type historyTxSource interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// A standby may cancel a long read to apply WAL. Retry once on the primary
// using the remaining request budget; never retry a logical report limit.
func runHistoryReport[T any](ctx context.Context, a *historyArchive, read func(*sql.Tx) (T, error)) (T, error) {
	run := func(db historyTxSource) (T, error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			var zero T
			return zero, err
		}
		defer tx.Rollback()
		return read(tx)
	}
	if a.pools.replica != nil {
		if conn, err := a.standbyConn(ctx); err == nil {
			result, err := run(conn)
			conn.Close()
			if err == nil || ctx.Err() != nil || errors.Is(err, errAnalysisTooLarge) {
				return result, err
			}
		}
		if a.monitor != nil && a.monitor.reportFallback != nil {
			a.monitor.reportFallback.Inc()
		}
	}
	return run(a.reportDB())
}
