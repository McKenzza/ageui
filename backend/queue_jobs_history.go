package main

import (
	"context"
	"encoding/json"
	"time"
)

type queueJobsPoint struct {
	At           int64    `json:"at"`
	Jobs         float64  `json:"jobs"`
	Peak         float64  `json:"peak_jobs"`
	UsedSlots    float64  `json:"used_slots"`
	AverageSlots *float64 `json:"average_slots"`
	Samples      int      `json:"samples"`
}
type queueJobsSeries struct {
	Name   string           `json:"name"`
	Points []queueJobsPoint `json:"points"`
}
type queueJobsHistory struct {
	Step      int64             `json:"step_seconds"`
	Compacted bool              `json:"compacted"`
	Series    []queueJobsSeries `json:"series"`
}

// Sum simultaneous observations before computing peaks. A missing qstat
// snapshot is a gap, whereas a valid count of zero is an idle queue.
func (store *metricsStore) queueJobsHistory(ctx context.Context, names []string, from, to int64, separate bool) (history queueJobsHistory, err error) {
	if store.monitor != nil {
		defer store.monitor.observeDB("metrics_read", time.Now(), &err)
	}
	start, step, nameColumn := utilizationBuckets(names, from, to, separate)
	history = queueJobsHistory{Step: step, Series: []queueJobsSeries{}}
	selectionNames, err := json.Marshal(names)
	if err != nil {
		return history, err
	}
	selection := "SELECT value FROM json_each($3)"
	fields := `json_extract(data,'$.jobs.count'),json_extract(data,'$.jobs.average_slots'),json_extract(data,'$.used_slots')`
	if store.cfg.driver == "postgres" {
		selection = "SELECT json_array_elements_text(CAST($3 AS json))"
		fields = `CAST(data::json->'jobs'->>'count' AS DOUBLE PRECISION),
 CAST(data::json->'jobs'->>'average_slots' AS DOUBLE PRECISION),
 CAST(data::json->>'used_slots' AS DOUBLE PRECISION)`
	}
	// Historical rollups contain five-minute means. Weight those observations
	// by sample count and never treat their peaks as raw one-minute maxima.
	rows, err := store.db.QueryContext(ctx, `WITH selected AS (`+selection+`),
 samples(name,sampled_at,jobs,avg_slots,used,weight,archived) AS (
 SELECT name,sampled_at,`+fields+`,1,0 FROM ageui_metric_samples
 WHERE cluster_id=$1 AND kind=$2 AND name IN (SELECT * FROM selected) AND sampled_at >= $4 AND sampled_at < $5
 UNION ALL
 SELECT name,sampled_at,`+fields+`,samples,1 FROM ageui_metric_rollups
 WHERE cluster_id=$1 AND kind=$2 AND name IN (SELECT * FROM selected)
 AND sampled_at >= (CAST($4 AS BIGINT)/300)*300 AND sampled_at < $5
 ), snapshots AS (
 SELECT `+nameColumn+` AS series_name, sampled_at, archived,MAX(weight) AS n,
 SUM(jobs) AS jobs, SUM(used) AS used,
 SUM(jobs*avg_slots) AS allocated
 FROM samples WHERE jobs IS NOT NULL GROUP BY 1,2,3
 ), buckets AS (
 SELECT *, (sampled_at-CAST($6 AS BIGINT))/CAST($7 AS BIGINT) AS bucket FROM snapshots
 )
 SELECT series_name,bucket,SUM(jobs*n)*1.0/SUM(n),MAX(jobs),
 SUM(used*n)*1.0/SUM(n),SUM(allocated*n)*1.0/NULLIF(SUM(jobs*n),0),SUM(n),MAX(archived)
 FROM buckets GROUP BY series_name,bucket ORDER BY series_name,bucket`,
		store.cfg.clusterID, queueMetricKind, string(selectionNames), from, to, start, step)
	if err != nil {
		return history, err
	}
	defer rows.Close()
	for rows.Next() {
		var p queueJobsPoint
		var name string
		var bucket int64
		var archived int
		if err := rows.Scan(&name, &bucket, &p.Jobs, &p.Peak, &p.UsedSlots, &p.AverageSlots, &p.Samples, &archived); err != nil {
			return history, err
		}
		p.At = start + bucket*step
		history.Compacted = history.Compacted || archived == 1
		last := len(history.Series) - 1
		if last < 0 || history.Series[last].Name != name {
			history.Series = append(history.Series, queueJobsSeries{Name: name})
			last++
		}
		history.Series[last].Points = append(history.Series[last].Points, p)
	}
	return history, rows.Err()
}
