package main

import (
	"context"
	"encoding/json"
	"time"
)

const maxUtilizationPoints = 360

type queueSlotPoint struct {
	At         int64   `json:"at"`
	UsedSlots  float64 `json:"used_slots"`
	TotalSlots float64 `json:"total_slots"`
	Samples    int     `json:"samples"`
}

type queueSlotHistory struct {
	StepSeconds int64            `json:"step_seconds"`
	Points      []queueSlotPoint `json:"points"`
}

func (store *metricsStore) queueSlotsHistory(ctx context.Context, names []string, from, to int64) (queueSlotHistory, error) {
	series, err := store.utilizationHistory(ctx, queueSlotsView, queueMetricKind, names, from, to)
	history := queueSlotHistory{StepSeconds: series.StepSeconds, Points: make([]queueSlotPoint, 0, len(series.Points))}
	for _, point := range series.Points {
		history.Points = append(history.Points, queueSlotPoint{
			At: point.At, UsedSlots: point.Used, TotalSlots: point.Total, Samples: point.Samples,
		})
	}
	return history, err
}

type utilizationPoint struct {
	At      int64   `json:"at"`
	Used    float64 `json:"used"`
	Total   float64 `json:"total"`
	Samples int     `json:"samples"`
}

type utilizationSeries struct {
	StepSeconds int64              `json:"step_seconds"`
	Points      []utilizationPoint `json:"points"`
}

func (store *metricsStore) utilizationHistory(ctx context.Context, view, kind string, names []string, from, to int64) (utilizationSeries, error) {
	const minute = int64(time.Minute / time.Second)
	start := from / minute * minute
	// Pick a whole-minute step that fits the requested range, including partial buckets.
	step := ((to-start-1)/(minute*maxUtilizationPoints) + 1) * minute
	history := utilizationSeries{StepSeconds: step, Points: make([]utilizationPoint, 0)}

	selectionNames, err := json.Marshal(names)
	if err != nil {
		return history, err
	}
	number := func(key string) string { return "CAST(json_extract(data, '$." + key + "') AS DOUBLE PRECISION)" }
	selection := "SELECT value FROM json_each($3)"
	if store.cfg.driver == "postgres" {
		number = func(key string) string { return "CAST(CAST(data AS json)->>'" + key + "' AS DOUBLE PRECISION)" }
		selection = "SELECT json_array_elements_text(CAST($3 AS json))"
	}
	var used, total string
	switch view {
	case nodeCPUView:
		total = number("processors")
		used = number("cpu_percent") + " * " + total + " / 100"
	case nodeRAMView:
		used, total = number("memory_used_bytes"), number("memory_total_bytes")
	default:
		used, total = number("used_slots"), number("total_slots")
	}
	// Nodes without capacity cannot contribute to CPU or RAM utilization.
	capacity := "total >= 0"
	if view != queueSlotsView {
		capacity = "total > 0"
	}
	rows, err := store.db.QueryContext(ctx, `WITH samples AS (
		SELECT sampled_at, `+used+` AS used, `+total+` AS total
		FROM ageui_metric_samples
		WHERE cluster_id = $1 AND kind = $2 AND name IN (`+selection+`)
			AND sampled_at >= $4 AND sampled_at < $5
	)
	SELECT (sampled_at - CAST($6 AS BIGINT)) / CAST($7 AS BIGINT) AS bucket,
		SUM(used) / COUNT(DISTINCT sampled_at), SUM(total) / COUNT(DISTINCT sampled_at), COUNT(DISTINCT sampled_at)
	FROM samples WHERE used IS NOT NULL AND `+capacity+`
	GROUP BY 1 ORDER BY 1`, store.cfg.clusterID, kind, string(selectionNames), from, to, start, step)
	if err != nil {
		return history, err
	}
	defer rows.Close()
	for rows.Next() {
		var point utilizationPoint
		var bucket int64
		if err := rows.Scan(&bucket, &point.Used, &point.Total, &point.Samples); err != nil {
			return history, err
		}
		point.At = start + bucket*step
		history.Points = append(history.Points, point)
	}
	return history, rows.Err()
}
