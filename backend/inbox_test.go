package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestInbox(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("inbox-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			store := func() *jobShareStore {
				s, err := openJobShares(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.db.Close() })
				return s
			}
			s := store()
			replica := store()
			a := application{shares: replica, origin: localOrigin, sessionTTL: time.Hour, allowClusterJobs: true}
			w := httptest.NewRecorder()
			if a.issueSession(w, httptest.NewRequest("POST", "/api/login", nil), "", "alice", "", oidcBinding{}, nil, false, nil) != "success" {
				t.Fatal("login")
			}
			cookie := w.Result().Cookies()[0]
			call := func(query, body string, want int) inboxPage {
				t.Helper()
				method := "GET"
				if body != "" {
					method = "POST"
				}
				r := httptest.NewRequest(method, "/api/notifications"+query, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", localOrigin)
				if want != 401 {
					r.AddCookie(cookie)
				}
				rec := httptest.NewRecorder()
				a.ServeHTTP(rec, r)
				if rec.Code != want {
					t.Fatalf("%d: %s", rec.Code, rec.Body.String())
				}
				var page inboxPage
				if want == 200 {
					if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
						t.Fatal(err)
					}
				}
				return page
			}
			call("", "", 401)
			add := func(owner string) {
				if err := s.addInbox(ctx, owner, inboxItem{Category: "jobs", Severity: "info", Kind: "hold", Job: 42}); err != nil {
					t.Fatal(err)
				}
			}
			add("bob")
			defer s.db.Exec("DELETE FROM ageui_inbox WHERE cluster_id=$1 OR cluster_id=$2", cfg.clusterID, cfg.clusterID+"-other")
			s.cluster += "-other"
			add("alice")
			s.cluster = cfg.clusterID
			for range inboxLimit + 1 {
				add("alice")
			}
			p := call("?category=jobs&severity=info&state=unread", "", 200)
			if p.Unread != inboxLimit+1 || len(p.Items) != inboxLimit || p.Next == 0 {
				t.Fatal(p)
			}
			tail := call(fmt.Sprintf("?before=%d", p.Next), "", 200)
			if len(tail.Items) != 1 || tail.Next != 0 {
				t.Fatal(tail)
			}
			call("", fmt.Sprintf("id=%d", tail.Items[0].ID), 204)
			if len(call("?state=read", "", 200).Items) != 1 {
				t.Fatal("read")
			}
			add("alice")
			call("", fmt.Sprintf("through=%d", p.Latest), 204)
			if call("?count=1", "", 200).Unread != 1 {
				t.Fatal("new notification was marked read")
			}
			call("", "id=0", 400)
			call("?before=-1", "", 400)
			var n int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM ageui_inbox WHERE (cluster_id=$1 OR cluster_id=$2) AND NOT is_read", cfg.clusterID, cfg.clusterID+"-other").Scan(&n); err != nil || n != 3 {
				t.Fatal(n, err)
			}
		})
	}
}

func TestInboxJobPreferences(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("jobs-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			n, err := s.inboxPreferences(ctx, "alice")
			if err != nil || n != (jobNotifications{Failed: true}) {
				t.Fatal(n, err)
			}
			for _, table := range []string{"ageui_inbox", "ageui_inbox_checkpoint", "ageui_inbox_preferences"} {
				defer s.db.Exec("DELETE FROM "+table+" WHERE cluster_id=$1", s.cluster)
			}
			f, err := os.CreateTemp(t.TempDir(), "accounting")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			now := time.Now()
			cache := &jobCache{updatedAt: now, byOwner: map[string][]job{}}
			a := application{shares: s, jobs: cache, accountingFile: f.Name()}
			var w notificationWatcher
			poll := func(want int) inboxPage {
				t.Helper()
				if err := a.pollInbox(ctx, &w, now); err != nil {
					t.Fatal(err)
				}
				p, err := s.inbox(ctx, "alice", "jobs", "", "", 0, false)
				if err != nil || p.Unread != want {
					t.Fatal(p, err)
				}
				return p
			}
			save := func(value string, want int) {
				t.Helper()
				r := httptest.NewRequest("POST", "/api/profile", strings.NewReader(url.Values{"user": {"alice"}, "inboxNotifications": {value}}.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				rec := httptest.NewRecorder()
				a.serveProfile(rec, r, "alice", "")
				if rec.Code != want {
					t.Fatal(rec.Code, rec.Body.String())
				}
			}
			line := func(owner string, failed, exit int) {
				if _, err := fmt.Fprintf(f, "q:n:g:%s:task:42:a:0:1:2:%d:%d:%d:12\n", owner, now.Unix(), failed, exit); err != nil {
					t.Fatal(err)
				}
			}
			line("alice", 1, 0)
			poll(0)
			a.notifyInbox(ctx, "alice", inboxItem{Category: "jobs", Kind: "hold"})
			line("alice", 0, 0)
			line("bob", 1, 1)
			line("alice", 1, 0)
			line("alice", 0, 9)
			p := poll(2)
			if p.Items[0].Kind != "failed" || !strings.Contains(string(p.Items[0].Details), `"exit":9`) {
				t.Fatal(p)
			}
			w = notificationWatcher{}
			poll(2)
			save(`{"waitMinutes":-1}`, 400)
			save(`{}`, 204)
			n, err = s.inboxPreferences(ctx, "alice")
			if err != nil || n != (jobNotifications{}) {
				t.Fatal(n, err)
			}
			line("alice", 1, 0)
			poll(2)
			save(`{"started":true,"held":true,"suspended":true,"resumed":true,"errorState":true}`, 204)
			poll(2)
			for i, status := range []string{"held", "running", "suspended", "running", "error"} {
				cache.byOwner["alice"] = []job{{ID: 7, Status: status, SubmittedAt: 5}}
				page := poll(i + 3)
				if got := page.Items[0].Kind; got != []string{"held", "started", "suspended", "resumed", "errorState"}[i] {
					t.Fatal(got)
				}
				poll(i + 3)
			}
		})
	}
}

func (s *jobShareStore) inbox(ctx context.Context, owner, category, severity, state string, before int64, countOnly bool) (inboxPage, error) {
	return s.visibleInbox(ctx, owner, category, severity, state, before, countOnly, access{roles: userMask})
}
