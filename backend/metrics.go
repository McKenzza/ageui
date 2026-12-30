package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/lib/pq"
	_ "modernc.org/sqlite"
)

const (
	metricsTimeout  = 5 * time.Second
	queueMetricKind = "queue"
	nodeMetricKind  = "node"
)

type metricsStore struct {
	agentSamples bool
	monitor      *backendMetrics
	db           *sql.DB
	cfg          metricsConfig

	schemaMu    sync.Mutex
	schemaReady bool
}

func openMetrics(cfg metricsConfig) (*metricsStore, error) {
	db, err := openDatabase(cfg, cfg.write)
	if db == nil || err != nil {
		return nil, err
	}
	return &metricsStore{db: db, cfg: cfg}, nil
}

func openDatabase(cfg metricsConfig, write bool) (*sql.DB, error) {
	var db *sql.DB
	switch cfg.driver {
	case "none":
		return nil, nil
	case "sqlite":
		path, err := filepath.Abs(cfg.sqlitePath)
		if err != nil {
			return nil, err
		}
		mode := "ro"
		if write {
			mode = "rwc"
		}
		query := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(3000)"}}
		endpoint := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query.Encode()}
		db, err = sql.Open("sqlite", endpoint.String())
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(1)
	case "postgres":
		connector, err := pq.NewConnector(cfg.postgresDSN)
		if err != nil {
			return nil, err
		}
		db = sql.OpenDB(connector)
		db.SetMaxOpenConns(4)
	default:
		return nil, fmt.Errorf("unknown database driver")
	}
	return db, nil
}

func (store *metricsStore) canWrite() bool {
	return store != nil && store.cfg.write
}

func (store *metricsStore) ensureSchema(ctx context.Context) error {
	store.schemaMu.Lock()
	defer store.schemaMu.Unlock()
	if store.schemaReady {
		return nil
	}
	tx, err := workerTx(ctx, store.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_metric_samples (
		cluster_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		name TEXT NOT NULL,
		sampled_at BIGINT NOT NULL,
		data TEXT NOT NULL,
		PRIMARY KEY (cluster_id, kind, name, sampled_at)
	)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_metric_samples_retention
		ON ageui_metric_samples (cluster_id, sampled_at)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_metric_rollups (
		cluster_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		name TEXT NOT NULL,
		sampled_at BIGINT NOT NULL,
		data TEXT NOT NULL,
		samples INTEGER NOT NULL,
		charts TEXT NOT NULL,
		PRIMARY KEY (cluster_id, kind, name, sampled_at)
	)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_metric_rollups_retention
		ON ageui_metric_rollups (cluster_id, sampled_at)`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	store.schemaReady = true
	return nil
}

type metricRow[T any] struct {
	name string
	data T
}

func writeMetrics[T any](ctx context.Context, store *metricsStore, kind string, at time.Time, rows []metricRow[T]) (opErr error) {
	if store.monitor != nil {
		defer store.monitor.observeDB("metrics_write", time.Now(), &opErr)
	}
	if len(rows) == 0 {
		return nil
	}
	if err := store.ensureSchema(ctx); err != nil {
		return err
	}
	tx, err := workerTx(ctx, store.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert, err := tx.PrepareContext(ctx, `INSERT INTO ageui_metric_samples (cluster_id, kind, name, sampled_at, data)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (cluster_id, kind, name, sampled_at) DO NOTHING`)
	if err != nil {
		return err
	}
	defer insert.Close()
	// Direct polling has one slot per minute. Agent intervals can be shorter.
	if !store.agentSamples {
		at = at.Truncate(time.Minute)
	}
	sampledAt := at.Unix()
	for _, row := range rows {
		data, err := json.Marshal(row.data)
		if err != nil {
			return err
		}
		if _, err := insert.ExecContext(ctx, store.cfg.clusterID, kind, row.name, sampledAt, string(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (store *metricsStore) expire(ctx context.Context, now time.Time) (opErr error) {
	if store.monitor != nil {
		defer store.monitor.observeDB("metrics_retention", time.Now(), &opErr)
	}
	if err := store.ensureSchema(ctx); err != nil {
		return err
	}
	cutoff := now.Add(-store.cfg.retention).Truncate(time.Minute)
	if err := store.expireTable(ctx, "ageui_metric_samples", cutoff.Unix()); err != nil {
		return err
	}
	return store.expireTable(ctx, "ageui_metric_rollups", cutoff.Truncate(metricsRollupInterval).Unix())
}

func (store *metricsStore) expireTable(ctx context.Context, table string, cutoff int64) error {
	const batchSize = 5000
	for {
		result, err := workerExec(ctx, store.db, `DELETE FROM `+table+`
			WHERE cluster_id = $1 AND (kind, name, sampled_at) IN (
				SELECT kind, name, sampled_at FROM `+table+`
				WHERE cluster_id = $2 AND sampled_at < $3 ORDER BY sampled_at LIMIT $4
			)`, store.cfg.clusterID, store.cfg.clusterID, cutoff, batchSize)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil || deleted < batchSize {
			return err
		}
	}
}

func (store *metricsStore) maintain(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var lastCleanup time.Time
	for {
		now := time.Now()
		if now.Sub(lastCleanup) >= time.Hour {
			cleanupCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
			err := store.expire(cleanupCtx, now)
			cancel()
			if err == nil {
				lastCleanup = now
			} else if ctx.Err() == nil {
				logMetricsFailure(ctx, store.cfg.driver, "retention", err)
			}
		}
		compactCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := store.compactMetrics(compactCtx, now)
		cancel()
		if err != nil && ctx.Err() == nil {
			logMetricsFailure(ctx, store.cfg.driver, "rollup", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func logMetricsFailure(ctx context.Context, driver, operation string, err error) {
	// Database errors may include connection details. Keep driver messages out of logs.
	attrs := []any{"driver", driver, "operation", operation, "error_type", fmt.Sprintf("%T", err)}
	if driver == "sqlite" {
		var sqliteError interface{ Code() int }
		if errors.As(err, &sqliteError) {
			attrs = append(attrs, "sqlite_code", sqliteError.Code())
		}
	}
	slog.WarnContext(ctx, "metrics_database_failed", attrs...)
}

type metricSample struct {
	SampledAt         int64              `json:"sampled_at"`
	Data              json.RawMessage    `json:"data"`
	ResolutionSeconds int                `json:"resolution_seconds,omitempty"`
	Samples           int                `json:"samples,omitempty"`
	Peaks             map[string]float64 `json:"peak_percent,omitempty"`
}

func (store *metricsStore) history(ctx context.Context, kind, name string, from, to int64) (history []metricSample, opErr error) {
	if store.monitor != nil {
		defer store.monitor.observeDB("metrics_read", time.Now(), &opErr)
	}
	rows, err := store.db.QueryContext(ctx, `SELECT sampled_at, data, 0, '' FROM ageui_metric_samples
		WHERE cluster_id = $1 AND kind = $2 AND name = $3 AND sampled_at >= $4 AND sampled_at < $5
		UNION ALL
		SELECT sampled_at, data, samples, charts FROM ageui_metric_rollups
		WHERE cluster_id = $1 AND kind = $2 AND name = $3 AND sampled_at >= $4 AND sampled_at < $5
		ORDER BY sampled_at`, store.cfg.clusterID, kind, name, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := make([]metricSample, 0)
	for rows.Next() {
		var sample metricSample
		var data, charts string
		if err := rows.Scan(&sample.SampledAt, &data, &sample.Samples, &charts); err != nil {
			return nil, err
		}
		sample.Data = json.RawMessage(data)
		if !json.Valid(sample.Data) {
			return nil, fmt.Errorf("invalid stored metric data")
		}
		if sample.Samples > 0 {
			sample.ResolutionSeconds = int(metricsRollupInterval / time.Second)
			var values map[string]rollupChart
			if err := json.Unmarshal([]byte(charts), &values); err != nil {
				return nil, err
			}
			for view, stats := range values {
				if stats.Peak != nil {
					if sample.Peaks == nil {
						sample.Peaks = make(map[string]float64)
					}
					sample.Peaks[view] = *stats.Peak
				}
			}
		}
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}
