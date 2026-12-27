package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

// Heartbeats are informational only. Elections still use the HA advisory lock.
const instanceSchema = `CREATE TABLE IF NOT EXISTS ageui_ha_instance(
 cluster text NOT NULL, id text NOT NULL, build text NOT NULL, seen timestamptz NOT NULL,
 ready boolean NOT NULL, term bigint NOT NULL, PRIMARY KEY(cluster,id))`

var instanceID = func() string {
	host, _ := os.Hostname()
	var suffix [6]byte
	rand.Read(suffix[:])
	return fmt.Sprintf("%s-%x", host, suffix)
}()

type systemInstance struct {
	ID    string    `json:"id"`
	Build string    `json:"build"`
	Role  string    `json:"role"`
	Ready bool      `json:"ready"`
	Seen  time.Time `json:"seen"`
}

func (a *application) watchInstances(ctx context.Context) {
	h := a.ha
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, _ = h.db.ExecContext(probe, `WITH expired AS (DELETE FROM ageui_ha_instance WHERE cluster=$1 AND seen<now()-interval '1 day')
 INSERT INTO ageui_ha_instance(cluster,id,build,seen,ready,term) VALUES($1,$2,$3,now(),$4,$5)
 ON CONFLICT(cluster,id) DO UPDATE SET seen=now(),ready=excluded.ready,term=excluded.term,build=excluded.build`, h.cluster, instanceID, buildID, h.ready(), h.term.Load())
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (a *application) instances(ctx context.Context) []systemInstance {
	h := a.ha
	if h == nil {
		return []systemInstance{{instanceID, buildID, "standalone", true, time.Now()}}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	rows, err := h.db.QueryContext(ctx, `SELECT id,build,seen,ready AND seen>now()-interval '15 seconds',
 CASE WHEN seen<=now()-interval '15 seconds' THEN 'stale' WHEN term>0 AND term=epoch THEN 'leader' ELSE 'standby' END
 FROM ageui_ha_instance JOIN ageui_ha_cluster USING(cluster) WHERE cluster=$1 ORDER BY seen DESC LIMIT 100`, h.cluster)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []systemInstance
	for rows.Next() {
		var i systemInstance
		if rows.Scan(&i.ID, &i.Build, &i.Seen, &i.Ready, &i.Role) != nil {
			return nil
		}
		out = append(out, i)
	}
	if rows.Err() != nil {
		return nil
	}
	return out
}

type systemMetrics map[string]map[string]float64

func (s systemMetrics) add(name, label string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	if s[name] == nil {
		s[name] = map[string]float64{}
	}
	s[name][label] += v
}

// Only estimate completion across consecutive samples of a growing offset.
func (s systemMetrics) rates(last *diagnosticSample, now time.Time) {
	elapsed := now.Sub(last.At).Seconds()
	if elapsed <= 0 {
		return
	}
	delta := func(key string) float64 { return s[key][""] - last.Metrics[key][""] }
	s.add("http_rate", "", delta("http_requests_total")/elapsed)
	if last.Metrics["accounting_committed_bytes"] == nil || s["accounting_size_bytes"][""] < last.Metrics["accounting_size_bytes"][""] {
		return
	}
	speed := delta("accounting_committed_bytes") / elapsed
	remaining := s["accounting_size_bytes"][""] - s["accounting_committed_bytes"][""]
	if speed > 0 {
		s.add("import_records_per_second", "", delta("history_import_records_total")/elapsed)
		if remaining > 0 {
			s.add("import_remaining_seconds", "", remaining/speed)
		}
	}
}

// Only expose fixed operational dimensions. Never return arbitrary registry labels.
func (m *backendMetrics) diagnosticSample(ctx context.Context) systemMetrics {
	s := systemMetrics{}
	families, err := m.Registry.Gather()
	if err != nil {
		return nil
	}
	buckets := map[float64]uint64{}
	var count uint64
	for _, f := range families {
		name := strings.TrimPrefix(f.GetName(), "ageui_")
		for _, point := range f.Metric {
			var label, status string
			for _, l := range point.Label {
				switch l.GetName() {
				case "source", "command", "pool", "database", "table", "kind", "result":
					label = l.GetValue()
				case "status":
					status = l.GetValue()
				}
			}
			v := point.GetGauge().GetValue() + point.GetCounter().GetValue()
			switch name {
			case "start_time_seconds", "ready", "auth_sessions_active", "ha_last_sync_timestamp_seconds", "ha_leader_changes_total",
				"grid_engine_snapshot_stale", "grid_engine_snapshot_timestamp_seconds", "grid_engine_command_errors_total", "grid_engine_commands_total", "grid_engine_command_timeouts_total",
				"db_up", "db_connections_in_use", "db_connections_max", "db_sqlite_size_bytes",
				"history_table_bytes", "history_index_bytes", "history_partitions", "history_last_analyze_timestamp_seconds", "history_replica_paused", "history_rollup_pending_hours", "history_rollup_lag_seconds", "history_postgres_sample_success",
				"history_import_ready", "history_import_progress_percent", "history_import_errors_total", "history_import_records_total", "history_import_last_update_timestamp_seconds", "accounting_size_bytes", "accounting_committed_bytes",
				"history_cache_bytes", "history_cache_entries", "smtp_monitor_active", "email_queue_size", "email_queue_retry", "email_last_success_timestamp_seconds", "email_queue_sample_success",
				"tls_certificate_expiry_timestamp_seconds", "smtp_tls_certificate_expiry_timestamp_seconds", "go_goroutines", "go_memstats_heap_alloc_bytes":
				s.add(name, label, v)
			case "history_cache_requests_total":
				for _, l := range point.Label {
					if l.GetName() == "result" {
						s.add(name, l.GetValue(), v)
					}
				}
			case "http_requests_total":
				s.add(name, "", v)
				if strings.HasPrefix(status, "5") {
					s.add("http_errors_total", "", v)
				}
			case "go_gc_duration_seconds":
				s.add("gc_total", "", float64(point.GetSummary().GetSampleCount()))
			case "grid_engine_command_duration_seconds", "db_query_duration_seconds":
				if name == "db_query_duration_seconds" {
					for _, l := range point.Label {
						if l.GetName() == "operation" {
							label = l.GetValue()
						}
					}
					if !strings.HasPrefix(label, "ping_") {
						continue
					}
					label = strings.TrimPrefix(label, "ping_")
				}
				h := point.GetHistogram()
				if h.GetSampleCount() > 0 {
					s.add(name, label, h.GetSampleSum()/float64(h.GetSampleCount()))
				}
			case "http_request_duration_seconds":
				h := point.GetHistogram()
				count += h.GetSampleCount()
				for _, b := range h.Bucket {
					buckets[b.GetUpperBound()] += b.GetCumulativeCount()
				}
			}
		}
	}
	for _, p := range []int{95, 99} {
		bound := math.Inf(1)
		for upper, n := range buckets {
			if count > 0 && n*100 >= count*uint64(p) {
				bound = min(bound, upper)
			}
		}
		s.add("http_percentile_seconds", fmt.Sprintf("p%d", p), bound)
	}
	for name, db := range m.pools {
		if !strings.HasPrefix(name, "history_replica") {
			continue
		}
		probe, cancel := context.WithTimeout(ctx, time.Second)
		var lag float64
		err := db.QueryRowContext(probe, `SELECT pg_wal_lsn_diff(pg_last_wal_receive_lsn(),pg_last_wal_replay_lsn()) WHERE pg_is_in_recovery()`).Scan(&lag)
		cancel()
		if err == nil {
			s.add("replay_lag_bytes", name, max(0, lag))
		}
	}
	return s
}

func (a *application) serveSystem(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	providers := a.providers.status(now)
	if a.mailer != nil {
		providers["smtp"] = a.providers.smtpStatus(now)
	}
	var sample *diagnosticSample
	if a.monitor != nil {
		sample = a.monitor.latest.Load()
	}
	workers := map[string]time.Time{}
	a.workers.Range(func(k, v any) bool { workers[k.(string)] = v.(time.Time); return true })
	writeJSON(w, 200, map[string]any{"workers": workers, "instance": instanceID, "instances": a.instances(r.Context()), "providers": providers, "sample": sample})
}

type diagnosticSample struct {
	At      time.Time     `json:"at"`
	Metrics systemMetrics `json:"metrics"`
}
