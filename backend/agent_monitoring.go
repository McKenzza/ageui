package main

import (
	"context"
	"crypto/tls"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"ageui/internal/buildinfo"
	"ageui/internal/monitoring"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const agentPollInterval = 30 * time.Second

type agentMetrics struct {
	*monitoring.Metrics
	readyUntil atomic.Int64
	qmaster    prometheus.Gauge
	lastPoll   prometheus.Gauge
	duration   *prometheus.HistogramVec
	failures   *prometheus.CounterVec
	peerExpiry atomic.Int64
	snapshots  map[string]*atomic.Int64
}

func newAgentMetrics(a *gridAgent, cert *tls.Certificate) *agentMetrics {
	m := &agentMetrics{snapshots: make(map[string]*atomic.Int64)}
	m.Metrics = monitoring.New("agent", buildinfo.ID(buildRevision), func() bool { return time.Now().Unix() < m.readyUntil.Load() })
	m.ObserveTLS(cert)
	labels := prometheus.Labels{"cluster": a.cluster, "cell": a.cell, "agent": a.id}
	f := promauto.With(prometheus.WrapRegistererWith(labels, m.Registry))
	if j := a.journal; j != nil {
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_accounting_lag_bytes", Help: "Bytes observed in the source beyond the last complete journal record."}, func() float64 { return float64(j.lag.Load()) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_accounting_last_success_timestamp_seconds", Help: "Last successful accounting scan."}, func() float64 { return float64(j.last.Load()) })
		f.NewCounterFunc(prometheus.CounterOpts{Name: "ageui_agent_accounting_rotations_total", Help: "Accounting stream transitions including rewrites and truncations."}, func() float64 { return float64(j.rotations.Load()) })
		for channel, offset := range j.acks {
			f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_accounting_pending_bytes", Help: "Journal bytes after the last confirmed consumer checkpoint. NaN before first confirmation.", ConstLabels: prometheus.Labels{"consumer": channel}}, func() float64 {
				pos := offset.Load()
				if pos < 0 {
					return math.NaN()
				}
				return float64(max(0, j.end.Load()-pos))
			})
		}
	}
	if b := a.buffer; b != nil {
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_buffer_bytes", Help: "Reserved bytes in pending metric batches."}, func() float64 { return float64(b.used.Load()) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_buffer_limit_bytes", Help: "Metric buffer capacity."}, func() float64 { return float64(b.limit) })
		f.NewCounterFunc(prometheus.CounterOpts{Name: "ageui_agent_buffer_evicted_records_total", Help: "Pending metric records evicted to make room for new batches."}, func() float64 { return float64(b.evicted.Load()) })
		f.NewCounterFunc(prometheus.CounterOpts{Name: "ageui_agent_buffer_lost_records_total", Help: "Metric records expired, evicted or lost on write."}, func() float64 { return float64(b.lost.Load()) })
	}
	if a.lease != nil {
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_collector_active", Help: "Whether this agent holds the collector lease."}, func() float64 {
			if a.currentCollector() != nil {
				return 1
			}
			return 0
		})
	}
	m.qmaster = f.NewGauge(prometheus.GaugeOpts{Name: "ageui_agent_qmaster_up", Help: "Whether the latest agent probe reached qmaster."})
	m.lastPoll = f.NewGauge(prometheus.GaugeOpts{Name: "ageui_agent_last_success_timestamp_seconds", Help: "Last successful qmaster probe, or zero before success."})
	m.duration = f.NewHistogramVec(prometheus.HistogramOpts{Name: "ageui_agent_command_duration_seconds", Help: "Client execution time including failures."}, []string{"operation"})
	m.failures = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_agent_command_errors_total", Help: "Failed client executions."}, []string{"operation"})
	// The set of sources is immutable after startup. A missing sample is not a
	// fresh snapshot. Zero means no successful poll and NaN means unknown age.
	for source := range collectionDefaults {
		if a.lease == nil && a.collector == nil && source != "jobs" && source != "nodes" && source != "usage" {
			continue
		}
		stamp := new(atomic.Int64)
		m.snapshots[source] = stamp
		sourceLabels := prometheus.Labels{"source": source}
		if a.lease != nil || a.collector != nil {
			f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_snapshot_stale", Help: "Active snapshot absent, failed or older than two collection intervals.", ConstLabels: sourceLabels}, func() float64 {
				if c := a.currentCollector(); c == nil || c.sources[source].read(time.Now()).Stale {
					return 1
				}
				return 0
			})
		}
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_snapshot_timestamp_seconds", Help: "Last successful full source command, or zero before success.", ConstLabels: sourceLabels}, func() float64 { return float64(stamp.Load()) })
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_snapshot_age_seconds", Help: "Age of the last successful full source command.", ConstLabels: sourceLabels}, func() float64 {
			last := stamp.Load()
			if last == 0 {
				return math.NaN()
			}
			return float64(max(0, time.Now().Unix()-last))
		})
	}
	for _, role := range []string{"server", "client"} {
		f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_agent_certificate_remaining_seconds", Help: "Lifetime remaining on the loaded server or most recently seen backend leaf certificate.", ConstLabels: prometheus.Labels{"role": role}}, func() float64 {
			expiry := a.certificate.NotAfter.Unix()
			if role == "client" {
				expiry = m.peerExpiry.Load()
				if expiry == 0 {
					return math.NaN()
				}
			}
			return float64(expiry - time.Now().Unix())
		})
	}
	return m
}

// Operation names are fixed by the agent, never supplied by a caller.
func (a *gridAgent) runClient(ctx context.Context, operation string, limit int, program string, args ...string) ([]byte, error) {
	start := time.Now()
	data, err := a.clients.LimitedOutput(ctx, limit, program, args...)
	a.observeCommand(operation, start, err, args)
	return data, err
}

func (a *gridAgent) observeCommand(operation string, start time.Time, err error, args []string) {
	if err != nil {
		a.recordFailure(operation)
	}
	if m := a.metrics; m != nil {
		m.duration.WithLabelValues(operation).Observe(time.Since(start).Seconds())
		failures := m.failures.WithLabelValues(operation)
		if err != nil {
			failures.Inc()
		} else if stamp := m.snapshots[operation]; a.lease == nil && a.collector == nil && stamp != nil && (operation != "jobs" || len(args) == 3 && args[2] == "*") {
			stamp.Store(time.Now().Unix())
		}
	}
}

func (a *gridAgent) startMonitoring(ctx context.Context, addr string, cert *tls.Certificate) error {
	a.metrics = newAgentMetrics(a, cert)
	if err := a.metrics.Start(addr, slog.Default()); err != nil {
		return err
	}
	go a.watchHealth(ctx)
	return nil
}

func (a *gridAgent) watchHealth(ctx context.Context) {
	ticker := time.NewTicker(agentPollInterval)
	defer ticker.Stop()
	for {
		a.pollHealth(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Share the command budget with requests. Never queue a backlog of probes.
func (a *gridAgent) pollHealth(parent context.Context) {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return
	}
	ctx, cancel := context.WithTimeout(parent, agentProbeTimeout)
	defer cancel()
	h := a.probe(ctx, nil)
	m := a.metrics
	if m == nil {
		if !h.Ready || ctx.Err() != nil {
			slog.Warn("standby agent not ready", "qmaster", h.Qmaster)
		}
		return
	}
	now := time.Now()
	if h.Qmaster && ctx.Err() == nil {
		m.qmaster.Set(1)
		m.lastPoll.Set(float64(now.Unix()))
	} else {
		m.qmaster.Set(0)
	}
	if h.Ready && ctx.Err() == nil {
		m.readyUntil.Store(now.Add(3 * agentPollInterval).Unix())
	} else {
		m.readyUntil.Store(0)
		slog.Warn("agent readiness check failed", "qmaster", h.Qmaster, "configuration", h.Configuration, "accounting", h.Accounting)
	}
}
