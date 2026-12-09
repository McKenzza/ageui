package main

import (
	"context"
	"database/sql"
	"encoding/json"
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
	db  *sql.DB
	cfg metricsConfig

	schemaMu    sync.Mutex
	schemaReady bool
}

func openMetrics(cfg metricsConfig) (*metricsStore, error) {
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
		if cfg.write {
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
		return nil, fmt.Errorf("unknown metrics database driver")
	}
	return &metricsStore{db: db, cfg: cfg}, nil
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
	tx, err := store.db.BeginTx(ctx, nil)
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

func writeMetrics[T any](ctx context.Context, store *metricsStore, kind string, at time.Time, rows []metricRow[T]) error {
	if len(rows) == 0 {
		return nil
	}
	if err := store.ensureSchema(ctx); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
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
	sampledAt := at.Truncate(time.Minute).Unix()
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

func (store *metricsStore) expire(ctx context.Context, now time.Time) error {
	if err := store.ensureSchema(ctx); err != nil {
		return err
	}
	const batchSize = 5000
	cutoff := now.Add(-store.cfg.retention).Truncate(time.Minute).Unix()
	for {
		result, err := store.db.ExecContext(ctx, `DELETE FROM ageui_metric_samples
			WHERE cluster_id = $1 AND (kind, name, sampled_at) IN (
				SELECT kind, name, sampled_at FROM ageui_metric_samples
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
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		cleanupCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		err := store.expire(cleanupCtx, time.Now())
		cancel()
		if err != nil && ctx.Err() == nil {
			logMetricsFailure(ctx, store.cfg.driver, "retention", err)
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
	slog.WarnContext(ctx, "metrics_database_failed", "driver", driver, "operation", operation, "error_type", fmt.Sprintf("%T", err))
}

type metricSample struct {
	SampledAt int64           `json:"sampled_at"`
	Data      json.RawMessage `json:"data"`
}

func (store *metricsStore) history(ctx context.Context, kind, name string, from, to int64) ([]metricSample, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT sampled_at, data FROM ageui_metric_samples
		WHERE cluster_id = $1 AND kind = $2 AND name = $3 AND sampled_at >= $4 AND sampled_at < $5
		ORDER BY sampled_at`, store.cfg.clusterID, kind, name, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := make([]metricSample, 0)
	for rows.Next() {
		var sample metricSample
		var data string
		if err := rows.Scan(&sample.SampledAt, &data); err != nil {
			return nil, err
		}
		sample.Data = json.RawMessage(data)
		if !json.Valid(sample.Data) {
			return nil, fmt.Errorf("invalid stored metric data")
		}
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}
