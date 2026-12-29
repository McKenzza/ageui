package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMaintenance(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dir := t.TempDir()
			cfg := metricsConfig{driver: driver, clusterID: fmt.Sprint(time.Now().UnixNano()), sqlitePath: filepath.Join(dir, "test.db"), postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN")}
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
				if err = s.initAppRoles(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.ensureInbox(ctx); err != nil {
				t.Fatal(err)
			}
			write := func(name, value string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write("qconf", "#!/bin/sh\necho alice\n")
			write("qmod", "#!/bin/sh\necho \"$*\" >> \"$FIXTURE/log\"\n")
			write("qhost", `#!/bin/sh
echo '<qhost><host name="n1.example.org"><queue name="a.q"><queuevalue name="slots_used">3</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string"></queuevalue></queue><queue name="b.q"><queuevalue name="slots_used">0</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string">d</queuevalue></queue></host></qhost>'`)
			a := application{shares: s, clusterID: s.cluster, origin: localOrigin, adminUsers: map[string]bool{}, admin: &adminActions{queueChanges: true, engine: &gridEngine{qstat: filepath.Join(dir, "qstat"), env: []string{"FIXTURE=" + dir, "PATH=/usr/bin:/bin"}}}}
			a.sessions.start("token", "alice", time.Now().Add(time.Hour))
			now := time.Now().Unix()
			m := maintenance{Node: "n1.example.org", Title: "service", Body: "update", Warn: now, Drain: now + 60, Start: now + 120, End: now + 600, Queues: []string{"a.q", "b.q"}}
			call := func(action string, want int) []maintenance {
				t.Helper()
				body, _ := json.Marshal(struct {
					maintenance
					Action string `json:"action"`
				}{m, action})
				method := "POST"
				if action == "" {
					method = "GET"
				}
				r := httptest.NewRequest(method, maintenancePath, bytes.NewReader(body))
				r.AddCookie(&http.Cookie{Name: cookieName, Value: "token"})
				r.Header.Set("Origin", localOrigin)
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s %d: %s", action, w.Code, w.Body.String())
				}
				var list []maintenance
				if action == "" && want == 200 {
					if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
						t.Fatal(err)
					}
				}
				return list
			}
			call("save", 403)
			a.adminUsers["alice"] = true
			call("save", 200)
			call("save", 409)
			original := m
			m = call("", 200)[0]
			call("cancel", 200)
			call("cancel", 409)
			m = original
			call("save", 200)
			if _, err = s.db.ExecContext(ctx, "UPDATE ageui_maintenance SET due=1 WHERE cluster_id=$1", s.cluster); err != nil {
				t.Fatal(err)
			}
			a.adminUsers["alice"] = false
			if err = a.startDue(ctx); err != nil {
				t.Fatal(err)
			}
			if d, err := s.drain(ctx, m.Node); err != nil || d != nil {
				t.Fatal("revoked operator started drain", d, err)
			}
			a.adminUsers["alice"] = true
			m = call("", 200)[0]
			if m.State != "failed" {
				t.Fatal(m)
			}
			call("save", 200)
			if _, err = s.db.ExecContext(ctx, "UPDATE ageui_maintenance SET due=1 WHERE cluster_id=$1", s.cluster); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = a.startDue(ctx); err != nil {
					t.Fatal(err)
				}
			}
			d, err := s.drain(ctx, m.Node)
			if err != nil || d == nil || len(d.Targets) != 1 || d.Targets[0] != "a.q@n1.example.org" {
				t.Fatal(d, err)
			}
			if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || string(log) != "-d a.q@n1.example.org\n" {
				t.Fatal(string(log), err)
			}
			if err = s.finishDrain(ctx, adminPlan{Node: m.Node, DrainID: d.ID}, "alice"); err != nil {
				t.Fatal(err)
			}
			var warnings int
			if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_announcements WHERE cluster_id=$1 AND NOT finished", s.cluster).Scan(&warnings); err != nil || warnings != 0 {
				t.Fatal(warnings, err)
			}
			for _, item := range call("", 200) {
				if item.State != "cancelled" && item.State != "done" {
					t.Fatal(item)
				}
			}
		})
	}
}
