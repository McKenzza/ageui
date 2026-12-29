package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestJobWatch(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("watch-%d", time.Now().UnixNano())}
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
			if err = s.ensureInbox(ctx); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"job_watches", "notification_queue", "notification_checkpoint", "inbox", "inbox_checkpoint", "notification_preferences", "inbox_preferences"} {
				defer s.db.Exec("DELETE FROM ageui_"+table+" WHERE cluster_id=$1", s.cluster)
			}
			file, err := os.CreateTemp(t.TempDir(), "accounting")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			a := application{shares: s, accountingFile: file.Name(), origin: localOrigin, sessionTTL: time.Hour, allowClusterJobs: true, mailer: &mailer{cfg: emailConfig{source: "auto"}}, jobs: &jobCache{updatedAt: time.Now(), byOwner: map[string][]job{"alice": {{ID: 42, SubmittedAt: 100}, {ID: 43, Tasks: "1-3", SubmittedAt: 100}, {ID: 44, SubmittedAt: 100}}, "bob": {{ID: 45, SubmittedAt: 100}}}}}
			a.jobDetails = func(_ context.Context, id int) ([]jobDetailField, error) {
				return []jobDetailField{{Name: "job_number", Value: fmt.Sprint(id)}, {Name: "owner", Value: "alice"}, {Name: "submission_time", Value: "100"}}, nil
			}
			w := httptest.NewRecorder()
			if a.issueSession(w, httptest.NewRequest("POST", "/api/login", nil), "", "alice", "alice@example.org", oidcBinding{}, nil, false, nil) != "success" {
				t.Fatal("login")
			}
			cookie := w.Result().Cookies()[0]
			call := func(id, submitted int, body string, want int) watchChannels {
				t.Helper()
				method := "GET"
				if body != "" {
					method = "POST"
				}
				r := httptest.NewRequest(method, fmt.Sprintf("/api/job-watches?id=%d&submitted=%d", id, submitted), strings.NewReader(body))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", localOrigin)
				r.AddCookie(cookie)
				rec := httptest.NewRecorder()
				a.ServeHTTP(rec, r)
				if rec.Code != want {
					t.Fatalf("%d: %s", rec.Code, rec.Body.String())
				}
				var ch watchChannels
				if want == 200 && json.Unmarshal(rec.Body.Bytes(), &ch) != nil {
					t.Fatal(rec.Body.String())
				}
				return ch
			}
			const both = "inbox=1&email=1&language=en"
			const cancel = "inbox=0&email=0&language=en"
			call(43, 100, both, 404)
			call(45, 100, both, 404)
			call(42, 99, both, 404)
			call(42, 100, both+"&address=other@example.org", 400)
			mailer := a.mailer
			a.mailer = nil
			call(42, 100, both, 409)
			call(42, 100, "inbox=1&email=0&language=ru", 200)
			a.mailer = mailer
			call(42, 100, both, 200)
			call(44, 100, both, 200)
			call(44, 100, cancel, 200)
			for _, tc := range []struct {
				query  string
				status int
			}{{"ids=42,44", 200}, {"ids=0", 400}, {"ids=42&ids=44", 400}, {"ids=42&owner=bob", 400}, {"ids=" + strings.Repeat("42,", 50) + "44", 400}} {
				r := httptest.NewRequest("GET", "/api/job-watches?"+tc.query, nil)
				r.AddCookie(cookie)
				rec := httptest.NewRecorder()
				a.ServeHTTP(rec, r)
				if rec.Code != tc.status || rec.Code == 200 && strings.TrimSpace(rec.Body.String()) != "[[42,100]]" {
					t.Fatalf("watch page %s: %d %s", tc.query, rec.Code, rec.Body)
				}
			}
			other, err := s.pageJobWatches(ctx, "bob", []int64{42})
			if err != nil || len(other) > 0 {
				t.Fatal(other, err)
			}
			if call(42, 100, "", 200) != (watchChannels{true, true}) || call(44, 100, "", 200) != (watchChannels{}) {
				t.Fatal("channel state")
			}
			appendLine := func(user string, id, submitted, exit int) {
				if _, err := fmt.Fprintf(file, "q:n:g:%s:task:%d:a:0:%d:101:%d:0:%d:12\n", user, id, submitted, time.Now().Unix(), exit); err != nil {
					t.Fatal(err)
				}
			}
			poll := func() {
				if err := a.pollInbox(ctx, &notificationWatcher{}, time.Now()); err != nil {
					t.Fatal(err)
				}
				a.pollNotifications(ctx, &notificationWatcher{})
			}
			appendLine("alice", 42, 99, 0)
			appendLine("bob", 42, 100, 0)
			appendLine("alice", 44, 100, 0)
			poll()
			if call(42, 100, "", 200) != (watchChannels{true, true}) {
				t.Fatal("wrong execution consumed watch")
			}
			appendLine("alice", 42, 100, 0)
			poll()
			poll()
			if call(42, 100, "", 200) != (watchChannels{}) {
				t.Fatal("watch not consumed")
			}
			verify := func(id int, kind string, total int) {
				t.Helper()
				p, err := s.inbox(ctx, "alice", "", "", "", 0, false)
				if err != nil || len(p.Items) != total || p.Items[0].Job != id || p.Items[0].Kind != kind {
					t.Fatalf("inbox %+v: %v", p, err)
				}
				now := time.Now().Add(2 * time.Minute)
				d, err := s.claimDelivery(ctx, now)
				if err != nil || !strings.Contains(d.body, fmt.Sprintf("#%d", id)) {
					t.Fatal(d, err)
				}
				sub, err := s.deliverySubscription(ctx, d)
				if err != nil || sub.Address != "alice@example.org" || sub.fingerprint() != d.fingerprint {
					t.Fatal(sub, err)
				}
				if err = s.finishDelivery(ctx, d, time.Time{}); err != nil {
					t.Fatal(err)
				}
				if _, err = s.claimDelivery(ctx, now); !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("duplicate mail", err)
				}
			}
			verify(42, "succeeded", 1)
			// One-off and global subscriptions must not send the same completion twice.
			if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ($1,'alice','alice@example.org','ldap','{"failed":true}',1)`, s.cluster); err != nil {
				t.Fatal(err)
			}
			if _, err = s.inboxPreferences(ctx, "alice"); err != nil {
				t.Fatal(err)
			}
			call(44, 100, both, 200)
			appendLine("alice", 44, 100, 7)
			poll()
			verify(44, "failed", 2)
			var count int
			if err = s.db.QueryRow("SELECT COUNT(*) FROM ageui_job_watches WHERE cluster_id=$1", s.cluster).Scan(&count); err != nil || count != 0 {
				t.Fatal(count, err)
			}
		})
	}
}
