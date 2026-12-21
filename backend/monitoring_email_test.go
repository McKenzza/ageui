package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSMTPFailureReason(t *testing.T) {
	for err, want := range map[error]string{
		&net.DNSError{Name: "private"}: "dns_error", syscall.ECONNREFUSED: "connection_refused", context.DeadlineExceeded: "timeout",
		&smtpFailure{"auth_failed", &textproto.Error{Code: 535}}:        "auth_failed",
		&smtpFailure{"recipient_rejected", &textproto.Error{Code: 550}}: "recipient_rejected",
		&smtpFailure{"tls_error", syscall.ECONNRESET}:                   "tls_error",
		&textproto.Error{Code: 451}:                                     "temporary_failure", &textproto.Error{Code: 554}: "permanent_failure",
	} {
		if got := smtpReason(err); got != want {
			t.Errorf("%v: %s want %s", err, got, want)
		}
	}
}

func TestSMTPStatusPrivate(t *testing.T) {
	a := &application{origin: localOrigin}
	a.sessions.start("token", "alice", time.Now().Add(time.Hour))
	status := func(path string, signedIn bool, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if signedIn {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d want %d", path, w.Code, want)
		}
		return w.Body.String()
	}
	const path = "/api/profile/email/status"
	status(path, true, 404)
	a.mailer = &mailer{}
	status(path, false, 401)
	if !strings.Contains(status(path, true, 200), "checking") {
		t.Fatal("no initial status")
	}
	now := time.Now()
	a.providers.install(providerSnapshot{SMTP: providerState{Status: "slow", CheckedAt: now, LatencyMS: 1400}, SMTPExpiry: 1234})
	if !strings.Contains(status(path, true, 200), "slow") || a.providers.smtpStatus(now.Add(3*time.Minute)).Status != "stale" {
		t.Fatal("freshness")
	}
	if strings.Contains(status("/api/auth/status", false, 200), "slow") {
		t.Fatal("SMTP status on login page")
	}
}

func TestEmailQueueMetrics(t *testing.T) {
	cfg := metricsConfig{driver: "sqlite", clusterID: "c", sqlitePath: t.TempDir() + "/test.db"}
	s, err := openJobShares(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	ctx := t.Context()
	if err = s.initNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	a := &application{mailer: &mailer{}, shares: s}
	m := a.initMonitoring(backendConfig{metrics: cfg})
	now := time.Now()
	for _, id := range []string{"a", "b", "c"} {
		if _, err = s.db.Exec(`INSERT INTO ageui_notification_queue(cluster_id,id,owner,subscription,body,created,due,attempts) VALUES('c',$1,'private-user','test','secret-command',$2,$2,0)`, id, now.Add(-time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.claimDelivery(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.finishDelivery(ctx, d, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.claimDelivery(ctx, now); err != nil {
		t.Fatal(err)
	}
	a.sampleEmailQueue(ctx)
	requireMetrics(t, m, `ageui_email_queue_size{cluster="c"} 3`, `ageui_email_queue_pending{cluster="c"} 1`, `ageui_email_queue_retry{cluster="c"} 1`, `ageui_email_queue_processing{cluster="c"} 1`, `ageui_email_queue_sample_success{cluster="c"} 1`)
	a.ha = &haCluster{}
	a.sampleEmailQueue(ctx)
	requireMetrics(t, m, `ageui_smtp_monitor_active{cluster="c"} 0`, `ageui_email_queue_sample_success{cluster="c"} 0`)
	a.ha.leader.Store(true)
	a.sampleEmailQueue(ctx)
	requireMetrics(t, m, `ageui_smtp_monitor_active{cluster="c"} 1`, `ageui_email_queue_sample_success{cluster="c"} 1`)
}
