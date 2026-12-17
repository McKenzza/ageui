package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

const (
	metricsRawWindow      = 24 * time.Hour
	metricsRollupInterval = 5 * time.Minute
)

type rollupChart struct {
	Used  float64  `json:"u"`
	Total float64  `json:"t"`
	Mask  int      `json:"m"`
	Peak  *float64 `json:"p,omitempty"`
}

type rollupKey struct {
	kind, name string
	at         int64
}

type metricRollup struct {
	rollupKey
	data, charts []byte
	samples      int
}

func (store *metricsStore) compactMetrics(ctx context.Context, now time.Time) (opErr error) {
	if store.monitor != nil {
		defer store.monitor.observeDB("metrics_rollup", time.Now(), &opErr)
	}
	if store.cfg.retention <= metricsRawWindow {
		return nil
	}
	if err := store.ensureSchema(ctx); err != nil {
		return err
	}
	cutoff := now.Add(-metricsRawWindow).Truncate(metricsRollupInterval).Unix()
	for batch := 0; batch < 12; batch++ {
		var oldest sql.NullInt64
		if err := store.db.QueryRowContext(ctx, `SELECT MIN(sampled_at) FROM ageui_metric_samples
			WHERE cluster_id = $1 AND sampled_at < $2`, store.cfg.clusterID, cutoff).Scan(&oldest); err != nil {
			return err
		}
		if !oldest.Valid {
			break
		}
		start := time.Unix(oldest.Int64, 0).Truncate(time.Hour)
		end := min(cutoff, start.Add(time.Hour).Unix())
		if err := store.compactRange(ctx, start.Unix(), end); err != nil {
			return err
		}
	}
	return nil
}

func (store *metricsStore) compactRange(ctx context.Context, from, to int64) error {
	tx, err := workerTx(ctx, store.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rollups, err := readMetricRollups(ctx, tx, store.cfg.clusterID, from, to)
	if err != nil {
		return err
	}
	if len(rollups) == 0 {
		return nil
	}
	insert, err := tx.PrepareContext(ctx, `INSERT INTO ageui_metric_rollups (cluster_id, kind, name, sampled_at, data, samples, charts)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (cluster_id, kind, name, sampled_at) DO NOTHING`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, row := range rollups {
		if _, err := insert.ExecContext(ctx, store.cfg.clusterID, row.kind, row.name, row.at, string(row.data), row.samples, string(row.charts)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ageui_metric_samples
		WHERE cluster_id = $1 AND sampled_at >= $2 AND sampled_at < $3`, store.cfg.clusterID, from, to); err != nil {
		return err
	}
	return tx.Commit()
}

func readMetricRollups(ctx context.Context, tx *sql.Tx, cluster string, from, to int64) ([]metricRollup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT kind, name, sampled_at, data FROM ageui_metric_samples
		WHERE cluster_id = $1 AND sampled_at >= $2 AND sampled_at < $3 ORDER BY kind, name, sampled_at`, cluster, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rollups []metricRollup
	var key rollupKey
	var samples []map[string]any
	var charts map[string]rollupChart
	flush := func() error {
		if len(samples) == 0 {
			return nil
		}
		data, err := json.Marshal(averageMetrics(samples))
		if err != nil {
			return err
		}
		stats, err := json.Marshal(charts)
		if err != nil {
			return err
		}
		rollups = append(rollups, metricRollup{rollupKey: key, data: data, charts: stats, samples: len(samples)})
		return nil
	}
	for rows.Next() {
		var next rollupKey
		var at int64
		var data string
		if err := rows.Scan(&next.kind, &next.name, &at, &data); err != nil {
			return nil, err
		}
		next.at = time.Unix(at, 0).Truncate(metricsRollupInterval).Unix()
		if next != key {
			if err := flush(); err != nil {
				return nil, err
			}
			key, samples, charts = next, nil, make(map[string]rollupChart)
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(data), &fields); err != nil {
			return nil, err
		}
		samples = append(samples, fields)
		addChartSamples(charts, next.kind, fields, int((at-next.at)/60))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return rollups, nil
}

func addChartSamples(charts map[string]rollupChart, kind string, fields map[string]any, minute int) {
	add := func(view, usedKey, totalKey string, percent bool) {
		used, hasUsed := fields[usedKey].(float64)
		total, hasTotal := fields[totalKey].(float64)
		if !hasUsed || !hasTotal || total < 0 || (total == 0 && kind == nodeMetricKind) {
			return
		}
		if percent {
			used = used * total / 100
		}
		chart := charts[view]
		chart.Used += used
		chart.Total += total
		chart.Mask |= 1 << minute
		if total > 0 {
			peak := 100 * used / total
			if chart.Peak == nil || peak > *chart.Peak {
				chart.Peak = &peak
			}
		}
		charts[view] = chart
	}
	if kind == queueMetricKind {
		add(queueSlotsView, "used_slots", "total_slots", false)
		return
	}
	add(nodeCPUView, "cpu_percent", "processors", true)
	add(nodeRAMView, "memory_used_bytes", "memory_total_bytes", false)
}

func averageMetrics(samples []map[string]any) map[string]any {
	fields := make(map[string][]any)
	for _, sample := range samples {
		for name, value := range sample {
			fields[name] = append(fields[name], value)
		}
	}
	result := make(map[string]any, len(fields))
	for name, values := range fields {
		last := values[len(values)-1]
		var observed any
		for _, value := range values {
			if value != nil {
				observed = value
			}
		}
		switch observed.(type) {
		case float64:
			var sum float64
			var count int
			for _, value := range values {
				if n, ok := value.(float64); ok {
					sum += n
					count++
				}
			}
			result[name] = sum / float64(count)
		case map[string]any:
			var nested []map[string]any
			for _, value := range values {
				if object, ok := value.(map[string]any); ok {
					nested = append(nested, object)
				}
			}
			result[name] = averageMetrics(nested)
		case []any:
			if name == "queues" {
				result[name] = averageQueueMetrics(values)
			} else {
				result[name] = last
			}
		default:
			result[name] = last
		}
	}
	return result
}

func averageQueueMetrics(values []any) []map[string]any {
	byQueue := make(map[string][]map[string]any)
	for _, value := range values {
		if queues, ok := value.([]any); ok {
			for _, item := range queues {
				if queue, ok := item.(map[string]any); ok {
					if name, ok := queue["name"].(string); ok {
						byQueue[name] = append(byQueue[name], queue)
					}
				}
			}
		}
	}
	names := make([]string, 0, len(byQueue))
	for name := range byQueue {
		names = append(names, name)
	}
	slices.Sort(names)
	result := make([]map[string]any, 0, len(names))
	for _, name := range names {
		result = append(result, averageMetrics(byQueue[name]))
	}
	return result
}
