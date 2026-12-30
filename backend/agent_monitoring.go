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
	m.qmaster = f.NewGauge(prometheus.GaugeOpts{Name: "ageui_agent_qmaster_up", Help: "Whether the latest agent probe reached qmaster."})
	m.lastPoll = f.NewGauge(prometheus.GaugeOpts{Name: "ageui_agent_last_success_timestamp_seconds", Help: "Last successful qmaster probe, or zero before success."})
	m.duration = f.NewHistogramVec(prometheus.HistogramOpts{Name: "ageui_agent_command_duration_seconds", Help: "Client execution time including failures."}, []string{"operation"})
	m.failures = f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_agent_command_errors_total", Help: "Failed client executions."}, []string{"operation"})
	// The set of sources is immutable after startup. A missing sample is not a
	// fresh snapshot. Zero means no successful poll and NaN means unknown age.
	for _, source := range []string{"jobs", "nodes", "usage"} {
		stamp := new(atomic.Int64)
		m.snapshots[source] = stamp
		sourceLabels := prometheus.Labels{"source": source}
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

// Operation names come only from the fixed allowlist or the two probe calls.
func (a *gridAgent) runClient(ctx context.Context, operation string, limit int, program string, args ...string) ([]byte, error) {
	start := time.Now()
	data, err := a.clients.LimitedOutput(ctx, limit, program, args...)
	if m := a.metrics; m != nil {
		m.duration.WithLabelValues(operation).Observe(time.Since(start).Seconds())
		failures := m.failures.WithLabelValues(operation)
		if err != nil {
			failures.Inc()
		} else if stamp := m.snapshots[operation]; stamp != nil && (operation != "jobs" || len(args) == 3 && args[2] == "*") {
			stamp.Store(time.Now().Unix())
		}
	}
	return data, err
}

func (a *gridAgent) startMonitoring(ctx context.Context, addr string, cert *tls.Certificate) error {
	a.metrics = newAgentMetrics(a, cert)
	if err := a.metrics.Start(addr, slog.Default()); err != nil {
		return err
	}
	go func() {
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
	}()
	return nil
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
	}
}
