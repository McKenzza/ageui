package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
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
			if !a.issueSession(w, httptest.NewRequest("POST", "/api/login", nil), "", "alice", "", oidcBinding{}, nil, false) {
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
