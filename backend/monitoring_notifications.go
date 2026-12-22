package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type noticeMetrics struct {
	created, read, aggregated, suppressed, cleaned prometheus.Counter
	failures                                       *prometheus.CounterVec
	unread, active, lastPoll, lastCleanup, sampled prometheus.Gauge
	delay, cleanupDuration                         prometheus.Histogram
}

type noticeStats struct {
	created, aggregated, suppressed int
	oldest                          int64
	completions                     bool
}

func (s *jobShareStore) notificationMetrics() *noticeMetrics {
	if s == nil || s.monitor == nil {
		return nil
	}
	return s.monitor.notices
}

func (m *noticeMetrics) fail(op string) {
	if m != nil {
		m.failures.WithLabelValues(op).Inc()
	}
}

// Called only after committing the changes counted in this batch.
func (m *noticeMetrics) record(s noticeStats) {
	if m == nil {
		return
	}
	m.created.Add(float64(s.created))
	m.aggregated.Add(float64(s.aggregated))
	m.suppressed.Add(float64(s.suppressed))
	if s.completions {
		m.delay.Observe(float64(s.oldest))
	}
}

func (a *application) initNoticeMetrics(f promauto.Factory, c notificationRetention) *noticeMetrics {
	const prefix = "ageui_notifications_"
	gauge := func(name, help string) prometheus.Gauge {
		return f.NewGauge(prometheus.GaugeOpts{Name: prefix + name, Help: help})
	}
	counter := func(name, help string) prometheus.Counter {
		return f.NewCounter(prometheus.CounterOpts{Name: prefix + name, Help: help})
	}
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: prefix + "worker_active", Help: "Whether this instance runs inbox background workers."}, func() float64 { return number(a.ha == nil || a.ha.leader.Load()) })
	gauge("cleanup_interval_seconds", "Configured time between inbox cleanup runs.").Set(c.interval.Seconds())
	m := &noticeMetrics{
		created:         counter("created_total", "New persisted inbox entries, including groups."),
		read:            counter("read_total", "Inbox entries marked read."),
		aggregated:      counter("aggregated_total", "Events folded into other inbox entries or ongoing incidents."),
		suppressed:      counter("suppressed_total", "Transient problems cleared before confirmation per inbox subscription."),
		cleaned:         counter("cleanup_total", "Inbox entries deleted by retention or capacity limits."),
		failures:        f.NewCounterVec(prometheus.CounterOpts{Name: prefix + "errors_total", Help: "Inbox failures by operation."}, []string{"operation"}),
		unread:          gauge("unread", "Unread inbox entries in this cluster."),
		active:          gauge("incidents_active", "Confirmed open incidents across inbox subscriptions."),
		sampled:         gauge("sample_success", "Latest shared inbox sample succeeded on the active worker."),
		lastPoll:        gauge("last_poll_timestamp_seconds", "Last successful local inbox worker cycle."),
		lastCleanup:     gauge("last_cleanup_timestamp_seconds", "Last successful local inbox cleanup."),
		delay:           f.NewHistogram(prometheus.HistogramOpts{Name: prefix + "delay_seconds", Help: "Age of the oldest matching job completion per inbox batch.", Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 900, 3600, 86400}}),
		cleanupDuration: f.NewHistogram(prometheus.HistogramOpts{Name: prefix + "cleanup_duration_seconds", Help: "Duration of an inbox cleanup run."}),
	}
	for _, op := range []string{"write", "api", "accounting", "poll", "favorites", "system", "cleanup", "sample"} {
		m.failures.WithLabelValues(op)
	}
	return m
}

func (a *application) sampleNotifications(parent context.Context) {
	m := a.shares.notificationMetrics()
	if m == nil {
		return
	}
	if a.ha != nil && !a.ha.leader.Load() {
		m.sampled.Set(0)
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	s := a.shares
	var unread int64
	var raw string
	err := s.ensureInbox(ctx)
	if err == nil {
		err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_inbox WHERE cluster_id=$1 AND NOT is_read", s.cluster).Scan(&unread)
	}
	var state map[string]incident
	if err == nil {
		err = s.db.QueryRowContext(ctx, "SELECT snapshot FROM ageui_incidents WHERE cluster_id=$1 AND channel='inbox'", s.cluster).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		} else if err == nil {
			err = json.Unmarshal([]byte(raw), &state)
		}
	}
	if err != nil {
		m.sampled.Set(0)
		if parent.Err() == nil {
			m.fail("sample")
		}
		return
	}
	active := 0
	for _, i := range state {
		if i.Item > 0 {
			active++
		}
	}
	m.unread.Set(float64(unread))
	m.active.Set(float64(active))
	m.sampled.Set(1)
}
