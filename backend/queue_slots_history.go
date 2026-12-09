package main

import (
	"context"
	"encoding/json"
	"time"
)

const maxQueueSlotPoints = 360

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
	const minute = int64(time.Minute / time.Second)
	start := from / minute * minute
	// Pick a whole-minute step that fits the requested range, including partial buckets.
	step := ((to-start-1)/(minute*maxQueueSlotPoints) + 1) * minute
	history := queueSlotHistory{StepSeconds: step, Points: make([]queueSlotPoint, 0)}

	queueNames, err := json.Marshal(names)
	if err != nil {
		return history, err
	}
	used, total := "json_extract(data, '$.used_slots')", "json_extract(data, '$.total_slots')"
	selection := "SELECT value FROM json_each($2)"
	if store.cfg.driver == "postgres" {
		used, total = "CAST(data AS json)->>'used_slots'", "CAST(data AS json)->>'total_slots'"
		selection = "SELECT json_array_elements_text(CAST($2 AS json))"
	}
	rows, err := store.db.QueryContext(ctx, `WITH samples AS (
		SELECT sampled_at, CAST(`+used+` AS DOUBLE PRECISION) AS used,
			CAST(`+total+` AS DOUBLE PRECISION) AS total
		FROM ageui_metric_samples
		WHERE cluster_id = $1 AND kind = 'queue' AND name IN (`+selection+`)
			AND sampled_at >= $3 AND sampled_at < $4
	)
	SELECT (sampled_at - CAST($5 AS BIGINT)) / CAST($6 AS BIGINT) AS bucket,
		SUM(used) / COUNT(DISTINCT sampled_at), SUM(total) / COUNT(DISTINCT sampled_at), COUNT(DISTINCT sampled_at)
	FROM samples WHERE used IS NOT NULL AND total IS NOT NULL
	GROUP BY 1 ORDER BY 1`, store.cfg.clusterID, string(queueNames), from, to, start, step)
	if err != nil {
		return history, err
	}
	defer rows.Close()
	for rows.Next() {
		var point queueSlotPoint
		var bucket int64
		if err := rows.Scan(&bucket, &point.UsedSlots, &point.TotalSlots, &point.Samples); err != nil {
			return history, err
		}
		point.At = start + bucket*step
		history.Points = append(history.Points, point)
	}
	return history, rows.Err()
}
