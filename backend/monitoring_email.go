package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type emailMetrics struct {
	sent, failed, retries, expired, queuedSent        prometheus.Counter
	lastSuccess, lastFailure                          prometheus.Gauge
	duration                                          prometheus.Histogram
	failures                                          *prometheus.CounterVec
	size, pending, retry, processing, oldest, sampled prometheus.Gauge
}

func (a *application) emailLeader() bool {
	return a.mailer != nil && (a.ha == nil || a.ha.leader.Load())
}

func (a *application) initEmailMetrics(f promauto.Factory) *emailMetrics {
	gauge := func(name, help string) prometheus.Gauge {
		return f.NewGauge(prometheus.GaugeOpts{Name: "ageui_" + name, Help: help})
	}
	counter := func(name, help string) prometheus.Counter {
		return f.NewCounter(prometheus.CounterOpts{Name: "ageui_email_" + name, Help: help})
	}
	gauge("smtp_enabled", "Whether SMTP is configured.").Set(number(a.mailer != nil))
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_smtp_monitor_active", Help: "Whether this instance is responsible for monitoring SMTP and delivery."}, func() float64 { return number(a.emailLeader()) })
	if a.mailer == nil {
		return nil
	}
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_smtp_up", Help: "Whether the latest SMTP check succeeded and is fresh."}, func() float64 {
		state := a.providers.smtpStatus(time.Now())
		return number(state.Status == "available" || state.Status == "slow")
	})
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_smtp_latency_seconds", Help: "Latest SMTP connection, authentication and NOOP check duration."}, func() float64 { return float64(a.providers.snapshot().SMTP.LatencyMS) / 1000 })
	f.NewGaugeFunc(prometheus.GaugeOpts{Name: "ageui_smtp_tls_certificate_expiry_timestamp_seconds", Help: "SMTP leaf certificate expiry or zero if not available."}, func() float64 { return float64(a.providers.snapshot().SMTPExpiry) })
	return &emailMetrics{
		sent:        counter("sent_total", "Messages accepted by SMTP, including profile tests."),
		queuedSent:  counter("queue_sent_total", "Queued notifications accepted by SMTP."),
		failed:      counter("failed_total", "Final delivery failures including failed profile tests."),
		retries:     counter("retries_total", "Repeated SMTP delivery attempts."),
		expired:     counter("queue_expired_total", "Notifications discarded at the delivery age limit."),
		lastSuccess: gauge("email_last_success_timestamp_seconds", "Last successful local delivery attempt."),
		lastFailure: gauge("email_last_failure_timestamp_seconds", "Last failed local delivery attempt, including temporary failures."),
		duration:    f.NewHistogram(prometheus.HistogramOpts{Name: "ageui_email_delivery_duration_seconds", Help: "Time per SMTP delivery attempt.", Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 15}}),
		failures:    f.NewCounterVec(prometheus.CounterOpts{Name: "ageui_email_errors_total", Help: "Mail subsystem errors by operation and bounded reason."}, []string{"operation", "reason"}),
		size:        gauge("email_queue_size", "Total notifications in the shared queue."),
		pending:     gauge("email_queue_pending", "Notifications awaiting their first attempt."),
		retry:       gauge("email_queue_retry", "Notifications awaiting another attempt."),
		processing:  gauge("email_queue_processing", "Notifications with an active delivery lease."),
		oldest:      gauge("email_queue_oldest_age_seconds", "Age of the oldest queued notification."),
		sampled:     gauge("email_queue_sample_success", "Whether the latest queue sample succeeded on the active worker."),
	}
}

func (a *application) emailError(op, reason string) {
	if a.monitor != nil && a.monitor.email != nil {
		a.monitor.email.failures.WithLabelValues(op, reason).Inc()
	}
}

func (a *application) emailDBError(event string) {
	a.emailError("queue", "database_error")
	slog.Warn(event, "reason", "database_error")
}

func (a *application) observeDelivery(start time.Time, op string, err error) {
	if a.monitor == nil || a.monitor.email == nil {
		return
	}
	m := a.monitor.email
	m.duration.Observe(time.Since(start).Seconds())
	if err == nil {
		m.sent.Inc()
		if op == "delivery" {
			m.queuedSent.Inc()
		}
		m.lastSuccess.SetToCurrentTime()
	} else {
		m.lastFailure.SetToCurrentTime()
		a.emailError(op, smtpReason(err))
		if op == "test" {
			m.failed.Inc()
		}
	}
}

func (a *application) sampleEmailQueue(parent context.Context) {
	m := a.monitor.email
	if m == nil || a.shares == nil {
		return
	}
	if !a.emailLeader() {
		m.sampled.Set(0)
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	now := time.Now().Unix()
	var size, pending, processing, oldest int64
	err := a.shares.db.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(CASE WHEN attempts=0 THEN 1 END),
 COUNT(CASE WHEN processing=1 AND due>$1 THEN 1 END),COALESCE(MIN(created),0)
 FROM ageui_notification_queue WHERE cluster_id=$2`, now, a.shares.cluster).Scan(&size, &pending, &processing, &oldest)
	if err != nil {
		m.sampled.Set(0)
		if parent.Err() == nil {
			a.emailDBError("notification_queue_sample_failed")
		}
		return
	}
	m.size.Set(float64(size))
	m.pending.Set(float64(pending))
	m.processing.Set(float64(processing))
	m.retry.Set(float64(size - pending - processing))
	age := int64(0)
	if size > 0 {
		age = max(0, now-oldest)
	}
	m.oldest.Set(float64(age))
	m.sampled.Set(1)
}
