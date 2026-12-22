package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNotificationRetry(t *testing.T) {
	for attempt, want := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 4 * time.Hour, 0} {
		if got := retryDelivery(&textproto.Error{Code: 451}, attempt+1); got != want {
			t.Fatal(attempt, got)
		}
	}
	if retryDelivery(&textproto.Error{Code: 550}, 1) != 0 || retryDelivery(nil, 1) != 0 || retryDelivery(errors.New("timeout"), 1) != time.Minute {
		t.Fatal("retry classification")
	}
}

func TestNotificationQueue(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("queue-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			if err = s.initNotifications(ctx); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"preferences", "checkpoint", "queue"} {
				defer func() { s.db.Exec("DELETE FROM ageui_notification_"+table+" WHERE cluster_id=$1", s.cluster) }()
			}
			if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ($1,'alice','alice@example.org','ldap','{"succeeded":true}',1)`, s.cluster); err != nil {
				t.Fatal(err)
			}
			f, err := os.CreateTemp(t.TempDir(), "accounting")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			appendJob := func(id int) {
				if _, err := fmt.Fprintf(f, "q:n:g:alice:task:%d:a:0:1:2:%d:0:0:12\n", id, time.Now().Unix()); err != nil {
					t.Fatal(err)
				}
			}
			a := &application{shares: s, accountingFile: f.Name(), jobs: &jobCache{}}
			appendJob(1)
			a.pollNotifications(ctx, &notificationWatcher{})
			appendJob(2)
			a.pollNotifications(ctx, &notificationWatcher{})
			// The same checkpoint is used by a newly started worker.
			a.pollNotifications(ctx, &notificationWatcher{})
			now := time.Now().Add(time.Minute)
			claims := make(chan error, 2)
			for range 2 {
				go func() {
					d, err := s.claimDelivery(ctx, now)
					if err == nil && (d.attempts != 1 || !strings.Contains(d.body, "Job #2: completed successfully") || !strings.Contains(queuedHTML(d.viewData), "Job #2")) {
						err = fmt.Errorf("wrong delivery %v", d)
					}
					claims <- err
				}()
			}
			first, second := <-claims, <-claims
			if first != nil {
				first, second = second, first
			}
			if first != nil || !errors.Is(second, sql.ErrNoRows) {
				t.Fatal(first, second)
			}
			d, err := s.claimDelivery(ctx, now.Add(deliveryLease))
			if err != nil || d.attempts != 2 || !strings.Contains(d.body, "#2") {
				t.Fatal(d, err)
			}
			stale := d
			stale.attempts--
			if err = s.finishDelivery(ctx, stale, time.Time{}); err != nil {
				t.Fatal(err)
			}
			if err = s.finishDelivery(ctx, d, now); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("DELETE FROM ageui_notification_preferences WHERE cluster_id=$1", s.cluster); err != nil {
				t.Fatal(err)
			}
			// An unsubscribed user must be skipped before accessing the SMTP client.
			if processed, err := a.deliverNotification(ctx, now); !processed || err != nil {
				t.Fatal("discard", processed, err)
			}
			if _, err = s.claimDelivery(ctx, now.Add(time.Hour)); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("not empty", err)
			}
		})
	}
}
