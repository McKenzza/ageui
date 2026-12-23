package main

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type historyPGMetrics struct {
	tables, indexes, partitions, analyzed *prometheus.GaugeVec
	pending, lag, ready, success, updated prometheus.Gauge
}

func newHistoryPGMetrics(f promauto.Factory) *historyPGMetrics {
	vec := func(name, help, label string) *prometheus.GaugeVec {
		return f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_history_" + name, Help: help}, []string{label})
	}
	gauge := func(name, help string) prometheus.Gauge {
		return f.NewGauge(prometheus.GaugeOpts{Name: "ageui_history_" + name, Help: help})
	}
	return &historyPGMetrics{
		tables:     vec("table_bytes", "PostgreSQL history table and TOAST bytes across all clusters and months.", "table"),
		indexes:    vec("index_bytes", "PostgreSQL history index bytes across all clusters and months.", "table"),
		partitions: vec("partitions", "Monthly partitions attached to the history table.", "table"),
		analyzed:   vec("last_analyze_timestamp_seconds", "Last successful AgeUI ANALYZE for this history group.", "kind"),
		pending:    gauge("rollup_pending_hours", "Number of UTC hours queued for recalculation."),
		lag:        gauge("rollup_lag_seconds", "Seconds since the oldest pending hour was first queued."),
		ready:      gauge("rollup_ready", "Whether all history rollups cover the current checkpoint."),
		success:    gauge("postgres_sample_success", "Whether the last PostgreSQL history sample succeeded."),
		updated:    gauge("postgres_sample_timestamp_seconds", "Last successful PostgreSQL history sample."),
	}
}

// The sampler never runs on a scrape. Limit label cardinality to the fixed
// parent table names, even on installations with years of partitions.
const historyStorageSQL = `WITH parents AS (
 SELECT c.oid,c.relname,c.relkind FROM pg_class c
 WHERE c.oid IN (to_regclass('ageui_history_job'),to_regclass('ageui_history_execution'),
 to_regclass('ageui_history_job_head'),to_regclass('ageui_history_daily'),to_regclass('ageui_history_rollup'))
), relations AS (
 SELECT relname,oid,false AS child FROM parents WHERE relkind='r'
 UNION ALL SELECT p.relname,i.inhrelid,true FROM parents p
 JOIN pg_inherits i ON p.oid=i.inhparent WHERE p.relkind='p'
)
SELECT p.relname,COALESCE(sum(pg_table_size(r.oid)),0),COALESCE(sum(pg_indexes_size(r.oid)),0),
 count(*) FILTER(WHERE r.child) FROM parents p LEFT JOIN relations r USING(relname) GROUP BY p.relname`

func (a *historyArchive) samplePostgres(ctx context.Context) (err error) {
	m := a.monitor.historyPG
	defer func() {
		m.success.Set(number(err == nil))
		if err == nil {
			m.updated.SetToCurrentTime()
		}
	}()
	var pending int64
	var lag, historyAt, rollupAt float64
	var ready bool
	err = a.workerDB().QueryRowContext(ctx, `SELECT count(*),
 COALESCE(GREATEST(0,extract(epoch FROM now()-min(queued_at))),0),
 count(*)=0 AND EXISTS(SELECT 1 FROM ageui_history_checkpoint c JOIN ageui_history_rollup_state s USING(cluster)
 WHERE c.cluster=$1 AND c.ready AND s.seeded AND c.committed=s.tracked),
 COALESCE((SELECT extract(epoch FROM analyzed_at) FROM ageui_history_maintenance WHERE cluster=$1 AND kind='history'),0),
 COALESCE((SELECT extract(epoch FROM analyzed_at) FROM ageui_history_maintenance WHERE cluster=$1 AND kind='rollup'),0)
 FROM ageui_history_pending WHERE cluster=$1`, a.cluster).Scan(&pending, &lag, &ready, &historyAt, &rollupAt)
	if err != nil {
		return err
	}
	type storage struct {
		table                     string
		size, indexes, partitions int64
	}
	var totals []storage
	rows, err := a.workerDB().QueryContext(ctx, historyStorageSQL)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r storage
		if err = rows.Scan(&r.table, &r.size, &r.indexes, &r.partitions); err != nil {
			return err
		}
		totals = append(totals, r)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	m.pending.Set(float64(pending))
	m.lag.Set(lag)
	m.ready.Set(number(ready))
	m.analyzed.WithLabelValues("history").Set(historyAt)
	m.analyzed.WithLabelValues("rollup").Set(rollupAt)
	for _, r := range totals {
		m.tables.WithLabelValues(r.table).Set(float64(r.size))
		m.indexes.WithLabelValues(r.table).Set(float64(r.indexes))
		m.partitions.WithLabelValues(r.table).Set(float64(r.partitions))
	}
	return nil
}

func (a *historyArchive) watchPostgres(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = a.samplePostgres(probe)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
