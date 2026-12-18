package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

const (
	maxUtilizationPoints = 360
	maxUtilizationSeries = 12
	maxSeparatePoints    = 2400
)

type queueSlotPoint struct {
	At         int64    `json:"at"`
	UsedSlots  float64  `json:"used_slots"`
	TotalSlots float64  `json:"total_slots"`
	Samples    int      `json:"samples"`
	Peak       *float64 `json:"peak_percent,omitempty"`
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
			At: point.At, UsedSlots: point.Used, TotalSlots: point.Total, Samples: point.Samples, Peak: point.Peak,
		})
	}
	return history, err
}

type utilizationPoint struct {
	At      int64    `json:"at"`
	Used    float64  `json:"used"`
	Total   float64  `json:"total"`
	Samples int      `json:"samples"`
	Peak    *float64 `json:"peak_percent,omitempty"`
}

type utilizationSeries struct {
	StepSeconds int64              `json:"step_seconds"`
	Points      []utilizationPoint `json:"points"`
}

type namedUtilizationSeries struct {
	Name   string             `json:"name"`
	Points []utilizationPoint `json:"points"`
}

type separateUtilizationSeries struct {
	StepSeconds int64                    `json:"step_seconds"`
	Series      []namedUtilizationSeries `json:"series"`
}

func (store *metricsStore) utilizationHistory(ctx context.Context, view, kind string, names []string, from, to int64) (utilizationSeries, error) {
	result, err := store.queryUtilization(ctx, view, kind, names, from, to, false)
	history := utilizationSeries{StepSeconds: result.StepSeconds, Points: make([]utilizationPoint, 0)}
	if len(result.Series) != 0 {
		history.Points = result.Series[0].Points
	}
	return history, err
}

func utilizationBuckets(names []string, from, to int64, separate bool) (start, step int64, nameColumn string) {
	unit := int64(time.Minute / time.Second)
	if from < time.Now().Add(-metricsRawWindow).Unix() {
		unit = int64(metricsRollupInterval / time.Second)
	}
	start = from / unit * unit
	maxPoints := maxUtilizationPoints
	nameColumn = "''"
	if separate {
		maxPoints = max(1, min(maxPoints, maxSeparatePoints/max(1, len(names))))
		nameColumn = "name"
	}
	// Older series align on five-minute boundaries so an archived interval is never split.
	step = ((to-start-1)/(unit*int64(maxPoints)) + 1) * unit
	return start, step, nameColumn
}

func (store *metricsStore) queryUtilization(ctx context.Context, view, kind string, names []string, from, to int64, separate bool) (separateUtilizationSeries, error) {
	start, step, nameColumn := utilizationBuckets(names, from, to, separate)
	history := separateUtilizationSeries{StepSeconds: step, Series: make([]namedUtilizationSeries, 0)}

	selectionNames, err := json.Marshal(names)
	if err != nil {
		return history, err
	}
	number := func(key string) string { return "CAST(json_extract(data, '$." + key + "') AS DOUBLE PRECISION)" }
	chartField := func(key string) string { return "json_extract(charts, '$." + view + "." + key + "')" }
	selection := "SELECT value FROM json_each($3)"
	if store.cfg.driver == "postgres" {
		number = func(key string) string { return "CAST(CAST(data AS json)->>'" + key + "' AS DOUBLE PRECISION)" }
		chartField = func(key string) string {
			return "json_extract_path_text(CAST(charts AS json), '" + view + "', '" + key + "')"
		}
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
	rows, err := store.db.QueryContext(ctx, `WITH raw AS (
		SELECT name, sampled_at, `+used+` AS used, `+total+` AS total
		FROM ageui_metric_samples
		WHERE cluster_id = $1 AND kind = $2 AND name IN (`+selection+`)
			AND sampled_at >= $4 AND sampled_at < $5
	), samples AS (
		SELECT name, sampled_at, used, total, 60 AS resolution, 1 AS mask,
			CASE WHEN total > 0 THEN 100 * used / total END AS peak
		FROM raw WHERE used IS NOT NULL AND `+capacity+`
		UNION ALL
		SELECT name, sampled_at, CAST(`+chartField("u")+` AS DOUBLE PRECISION),
			CAST(`+chartField("t")+` AS DOUBLE PRECISION), 300, CAST(`+chartField("m")+` AS INTEGER),
			CAST(`+chartField("p")+` AS DOUBLE PRECISION)
		FROM ageui_metric_rollups
		WHERE cluster_id = $1 AND kind = $2 AND name IN (`+selection+`)
			AND sampled_at >= (CAST($4 AS BIGINT) / 300) * 300 AND sampled_at < $5
	), intervals AS (
		SELECT (sampled_at - CAST($6 AS BIGINT)) / CAST($7 AS BIGINT) AS bucket, `+nameColumn+` AS series_name,
			SUM(used) AS used, SUM(total) AS total, MAX(peak) AS peak,
			MAX(mask & 1) + MAX((mask & 2) / 2) + MAX((mask & 4) / 4) +
			MAX((mask & 8) / 8) + MAX((mask & 16) / 16) AS observations
		FROM samples WHERE mask > 0
		GROUP BY 1, 2, sampled_at, resolution
	)
	SELECT bucket, SUM(used) / SUM(observations), SUM(total) / SUM(observations), SUM(observations),
		series_name, MAX(peak)
	FROM intervals GROUP BY bucket, series_name ORDER BY series_name, bucket`,
		store.cfg.clusterID, kind, string(selectionNames), from, to, start, step)
	if err != nil {
		return history, err
	}
	defer rows.Close()
	for rows.Next() {
		var point utilizationPoint
		var bucket int64
		var name string
		var peak sql.NullFloat64
		if err := rows.Scan(&bucket, &point.Used, &point.Total, &point.Samples, &name, &peak); err != nil {
			return history, err
		}
		point.At = start + bucket*step
		if peak.Valid && (separate || len(names) == 1) && step > int64(time.Minute/time.Second) {
			point.Peak = &peak.Float64
		}
		last := len(history.Series) - 1
		if last < 0 || history.Series[last].Name != name {
			history.Series = append(history.Series, namedUtilizationSeries{Name: name})
			last++
		}
		history.Series[last].Points = append(history.Series[last].Points, point)
	}
	return history, rows.Err()
}
