package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type clusterMetrics struct {
	commands, commandErrors, commandTimeouts, csrf, denied, shares *prometheus.CounterVec
	duration                                                       *prometheus.HistogramVec
	active, waiting, nodes, queues, slots, used, activeShares      prometheus.Gauge
	jobs, updated, stale                                           *prometheus.GaugeVec
	archive                                                        *archiveMetrics
}

type archiveMetrics struct {
	size, offset, lag, progress, ready, updated prometheus.Gauge
	records, skipped, errors                    prometheus.Counter
	duration                                    prometheus.Histogram
}

func (m *backendMetrics) initCluster(f promauto.Factory, archive, shares bool) {
	gauge := func(name, help string) prometheus.Gauge {
		return f.NewGauge(prometheus.GaugeOpts{Name: "ageui_" + name, Help: help})
	}
	counter := func(name, help, label string) *prometheus.CounterVec {
		return f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_" + name, Help: help}, []string{label})
	}
	m.commands = counter("grid_engine_commands_total", "Grid Engine command attempts including admission failures.", "command")
	m.commandErrors = counter("grid_engine_command_errors_total", "Failed Grid Engine command attempts.", "command")
	m.commandTimeouts = counter("grid_engine_command_timeouts_total", "Grid Engine attempts exceeding the caller deadline.", "command")
	m.duration = f.NewHistogramVec(prometheus.HistogramOpts{Name: "ageui_grid_engine_command_duration_seconds", Help: "Command duration including capacity wait."}, []string{"command"})
	m.active = gauge("grid_engine_commands_in_flight", "Executing Grid Engine commands.")
	m.waiting = gauge("grid_engine_commands_waiting", "Grid Engine commands waiting for capacity.")
	m.jobs = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_grid_engine_jobs", Help: "Jobs in the latest scheduler snapshot."}, []string{"state"})
	m.updated = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_grid_engine_snapshot_timestamp_seconds", Help: "Last successful snapshot update, zero before the first update."}, []string{"source"})
	m.stale = f.NewGaugeVec(prometheus.GaugeOpts{Name: "ageui_grid_engine_snapshot_stale", Help: "Snapshot unavailable or marked stale."}, []string{"source"})
	m.nodes = gauge("grid_engine_nodes", "Hosts in the node snapshot.")
	m.queues = gauge("grid_engine_queues", "Queues in the slot snapshot.")
	m.slots = gauge("grid_engine_slots", "Configured slots summed across queues.")
	m.used = gauge("grid_engine_slots_used", "Used slots summed across queues.")
	m.csrf = counter("csrf_rejected_total", "Rejected origin checks.", "reason")
	m.denied = counter("access_denied_total", "Requests rejected by session, ownership or link visibility checks.", "operation")
	m.shares = counter("job_shares_total", "Job link creation, revocation, resolution and unavailable link lookups.", "operation")
	if shares {
		m.activeShares = gauge("job_shares_active", "Unexpired job links in initialized storage.")
	}
	if archive {
		m.archive = &archiveMetrics{
			size:     gauge("accounting_size_bytes", "Last accounting size observed by the importer."),
			offset:   gauge("accounting_committed_bytes", "Last committed source offset observed by the importer."),
			lag:      gauge("accounting_lag_bytes", "Uncommitted bytes at the latest importer file check."),
			progress: gauge("history_import_progress_percent", "Initial import completion percentage."),
			ready:    gauge("history_import_ready", "History archive ready for reads."),
			updated:  gauge("history_import_last_update_timestamp_seconds", "Last committed archive update as Unix time."),
			records:  f.NewCounter(prometheus.CounterOpts{Name: "ageui_history_import_records_total", Help: "Execution records committed by this process."}),
			skipped:  f.NewCounter(prometheus.CounterOpts{Name: "ageui_history_import_skipped_total", Help: "Non-comment records rejected by the archive parser, including retries."}),
			errors:   f.NewCounter(prometheus.CounterOpts{Name: "ageui_history_import_errors_total", Help: "Failed accounting import passes."}),
			duration: f.NewHistogram(prometheus.HistogramOpts{Name: "ageui_history_import_duration_seconds", Help: "Accounting import pass duration.", Buckets: []float64{.01, .1, 1, 5, 15, 60, 300, 900, 3600, 14400}}),
		}
	}
}

func (m *backendMetrics) deny(op string) {
	if m != nil {
		m.denied.WithLabelValues(op).Inc()
	}
}

func (m *backendMetrics) share(op string) {
	if m != nil {
		m.shares.WithLabelValues(op).Inc()
		if op == "unavailable" {
			m.deny("resolve")
		}
	}
}

func (g *gridEngine) runCommand(ctx context.Context, path string, run func() error) error {
	m := g.monitor
	if m == nil {
		return g.commands.Run(ctx, run)
	}
	command := filepath.Base(path)
	switch command {
	case "qstat", "qquota", "qhost", "qconf", "qhold", "qrls", "qdel", "qmod":
	default:
		command = "other"
	}
	start := time.Now()
	m.waiting.Inc()
	admitted := false
	err := g.commands.Run(ctx, func() error {
		admitted = true
		m.waiting.Dec()
		m.active.Inc()
		defer m.active.Dec()
		return run()
	})
	if !admitted {
		m.waiting.Dec()
	}
	m.duration.WithLabelValues(command).Observe(time.Since(start).Seconds())
	m.commands.WithLabelValues(command).Inc()
	if err != nil {
		m.commandErrors.WithLabelValues(command).Inc()
		if ctx.Err() == context.DeadlineExceeded {
			m.commandTimeouts.WithLabelValues(command).Inc()
		}
	}
	return err
}

func (a *application) sampleCluster(ctx context.Context) {
	m := a.monitor
	if a.jobs != nil {
		s, _ := a.captureSnapshot()
		snapshot := func(source string, at *time.Time, stale bool) {
			var timestamp int64
			if at != nil && !at.IsZero() {
				timestamp = at.Unix()
			} else {
				stale = true
			}
			m.updated.WithLabelValues(source).Set(float64(timestamp))
			m.stale.WithLabelValues(source).Set(number(stale))
		}
		snapshot("jobs", &s.JobsAt, s.JobsStale)
		snapshot("queues", s.SlotsAt, s.SlotsStale)
		snapshot("nodes", s.Nodes.UpdatedAt, s.Nodes.Stale)
		counts := map[string]int{"running": 0, "pending": 0, "held": 0, "suspended": 0, "error": 0, "unknown": 0}
		for _, jobs := range s.Jobs {
			for _, j := range jobs {
				state := j.Status
				if _, ok := counts[state]; !ok {
					state = "unknown"
				}
				counts[state]++
			}
		}
		for state, n := range counts {
			m.jobs.WithLabelValues(state).Set(float64(n))
		}
		var total, used int
		for _, q := range s.Slots {
			total += q.Total
			used += q.Used
		}
		m.slots.Set(float64(total))
		m.used.Set(float64(used))
		m.queues.Set(float64(len(s.Slots)))
		m.nodes.Set(float64(len(s.Nodes.Nodes)))
		if ar := s.Archive; ar != nil {
			m.archive.progress.Set(float64(ar.Percent))
			m.archive.ready.Set(number(ar.State == "ready"))
			if ar.UpdatedAt != nil {
				m.archive.updated.Set(float64(ar.UpdatedAt.Unix()))
			}
		}
	}
	if store := a.shares; store != nil && store.mu.TryLock() {
		ready := store.ready
		store.mu.Unlock()
		if ready {
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			start := time.Now()
			var n int
			err := store.db.QueryRowContext(check, "SELECT count(*) FROM ageui_job_shares WHERE cluster_id=$1 AND expires_at>$2", store.cluster, time.Now().Unix()).Scan(&n)
			m.observeDB("share_count", start, &err)
			if err == nil {
				m.activeShares.Set(float64(n))
			}
		}
	}
}

func (m *archiveMetrics) checkpoint(size, offset int64) {
	m.size.Set(float64(size))
	m.offset.Set(float64(offset))
	m.lag.Set(float64(max(0, size-offset)))
}
