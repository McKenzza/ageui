package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditRetentionConfig(t *testing.T) {
	for _, tc := range []struct {
		env, flag string
		days      int
	}{
		{"", "", 90}, {"12", "", 12}, {"bad", "--audit-days=3", 3}, {"0", "", 0}, {"36501", "", 0}, {"bad", "", 0},
	} {
		t.Setenv("AGEUI_AUDIT_DAYS", tc.env)
		cfg, err := parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), strings.Fields(tc.flag))
		if (err == nil) != (tc.days != 0) || err == nil && cfg.auditDays != tc.days {
			t.Fatal(tc, err)
		}
	}
}

func TestAudit(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			cfg := metricsConfig{driver: driver, clusterID: fmt.Sprint(time.Now().UnixNano()), sqlitePath: filepath.Join(t.TempDir(), "audit.db"), postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN")}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("requires disposable PostgreSQL")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			ctx := t.Context()
			if s.postgres {
				if err := s.initAppRoles(ctx); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := s.initAudit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			j := job{ID: 42, Name: "private", Status: "pending", UserHold: new(bool)}
			live := map[string][]job{"alice": {j}}
			a := &application{shares: s, auditDays: 90, origin: localOrigin, adminUsers: map[string]bool{"root": true},
				jobs: &jobCache{byOwner: live}, liveJobs: func(context.Context, string) (map[string][]job, error) { return live, nil },
				changeJob: func(context.Context, string, int, string) error { return nil }}
			a.roles.Store(&gridRoles{managers: map[string]bool{"alice": true}})
			request := func(owner, path, body string, want int) string {
				t.Helper()
				method := "GET"
				if body != "" {
					method = "POST"
				}
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				r.Header.Set("Origin", localOrigin)
				r.Header.Set("Content-Type", "application/json")
				if owner != "" {
					token := "ldap.private-" + owner
					a.sessions.start(token, owner, time.Now().Add(time.Hour))
					r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s: %d %s", path, w.Code, w.Body)
				}
				return w.Body.String()
			}
			const path = "/api/admin/audit"
			request("", "/api/admin/system", "", 401)
			request("alice", "/api/admin/system", "", 403)
			request("root", "/api/admin/system", "", 200)
			request("", "/api/admin/agents", "", 401)
			request("alice", "/api/admin/agents", "", 403)
			if !strings.Contains(request("root", "/api/admin/agents", "", 200), `"agents":[]`) {
				t.Fatal("expected local mode")
			}
			const body = `{"action":"hold","name":"private"}`
			request("alice", "/api/jobs/42/actions", body, 204)
			a.changeJob = func(context.Context, string, int, string) error { return errors.New("private") }
			request("alice", "/api/jobs/42/actions", body, 502)
			request("alice", "/api/jobs/42/actions", "private", 400)
			request("", "/api/jobs/42/actions", body, 401)
			request("alice", path, "", 403)
			request("", path, "", 401)
			request("root", path+"?cursor=x", "", 400)
			read := func(query string) auditPage {
				t.Helper()
				raw := request("root", path+query, "", 200)
				var page auditPage
				if strings.Contains(raw, "private") || json.Unmarshal([]byte(raw), &page) != nil {
					t.Fatal(raw)
				}
				return page
			}
			page := read("")
			if len(page.Entries) != 4 || page.Entries[0].Result != "denied" || page.Entries[2].Result != "failed" || page.Entries[2].Reason != "job_action_failed" {
				t.Fatal(page)
			}
			p := read("?action=hold&user=alice&object=42&result=success&from=1")
			if len(p.Entries) != 1 {
				t.Fatal(p)
			}
			e := p.Entries[0]
			if e.Role != "manager" || e.Method != "ldap" || e.Before != "pending" || e.After != "pending" || e.RequestID == "" || e.IP == "" {
				t.Fatal(e)
			}
			if len(read("?to=1").Entries) != 0 {
				t.Fatal("time filter")
			}
			request("root", path+"?objectType=unknown", "", 400)
			request("root", path+"?objectType=user&objectType=user", "", 400)
			request("alice", path+"?object=bob&objectType=user", "", 403)
			for _, action := range []string{"roles.create", "roles.assign", "sessions.end", "users.block", "add-manager.confirm"} {
				event := e
				event.Action, event.Object = action, "bob"
				s.recordAudit(ctx, &auditWriter{entry: event})
			}
			if len(read("?object=bob").Entries) != 5 || len(read("?object=bob&objectType=user").Entries) != 4 || len(read("?object=bob&objectType=user&action=roles.create").Entries) != 0 {
				t.Fatal("account target filter")
			}
			s.cluster += "other"
			if len(read("").Entries) != 0 {
				t.Fatal("cluster leak")
			}
			for range 51 {
				s.recordAudit(ctx, &auditWriter{entry: e})
			}
			e.Time = 1
			s.recordAudit(ctx, &auditWriter{entry: e})
			page = read("")
			if len(page.Entries) != 50 || page.Next == "" || len(read("?cursor="+page.Next).Entries) != 1 {
				t.Fatal("paging or retention")
			}
			batch := batchReport{ID: "expired", Started: auditCutoff(100)}
			for range 2 {
				if err := s.saveBatch(ctx, "alice", batch); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := s.expireAudit(ctx, 90); err != nil || n != 1 {
				t.Fatal("cleanup", n, err)
			}
			var batches int
			if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM ageui_batch WHERE cluster_id=$1", s.cluster).Scan(&batches); err != nil || batches != 0 {
				t.Fatal(batches, err)
			}
			delete(a.adminUsers, "root")
			request("root", path, "", 403)
			if s.postgres {
				if _, err := s.db.ExecContext(ctx, "INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by) VALUES($1,'alice','administrator','test')", s.cluster); err != nil {
					t.Fatal(err)
				}
				request("alice", path, "", 200)
				if _, err := s.db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1", s.cluster); err != nil {
					t.Fatal(err)
				}
				request("alice", path, "", 403)
			}
		})
	}
}
