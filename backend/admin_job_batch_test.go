package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdminActionsJobBatch(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dir := t.TempDir()
			cfg := metricsConfig{driver: driver, sqlitePath: dir + "/jobs.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("job-batch-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			store, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			if store.postgres {
				if err := store.initAppRoles(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if err = store.initAudit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, "qconf"), []byte("#!/bin/sh\ncase $1 in -sm) echo manager;; -so) echo alice; echo carol;; *) exit 1;; esac\n"), 0700); err != nil {
				t.Fatal(err)
			}
			g := &gridEngine{qstat: dir + "/qstat", adminJobActions: true}
			a := application{origin: localOrigin, allowClusterJobs: true, admin: &adminActions{engine: g}, jobs: &jobCache{}, shares: store, auditDays: 90, clusterID: cfg.clusterID}
			a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": true, "carol": true}})
			for _, name := range []string{"alice", "carol", "bob"} {
				a.sessions.start(name, name, time.Now().Add(time.Hour))
			}
			var mu sync.Mutex
			var calls []string
			var changed bool
			a.liveJobs = func(_ context.Context, user string) (map[string][]job, error) {
				jobs := map[string][]job{}
				for id := 1; id <= 6; id++ {
					owner := "bob"
					j := job{ID: id, Name: "test", Status: "pending", SubmissionTime: "stamp"}
					switch id {
					case 1:
						j.Tasks = "1-5:2"
					case 2:
						if user != "*" || changed {
							j.SubmissionTime = "new"
						}
					case 4:
						j.Status = "running"
					case 5:
						owner = "alice"
					}
					if user == owner || user == "*" {
						jobs[owner] = append(jobs[owner], j)
					}
				}
				return jobs, nil
			}
			a.changeJob = func(_ context.Context, action string, id int, tasks string) error {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, action+" "+jobTarget(id, tasks))
				if id == 3 {
					return errors.New("unconfirmed")
				}
				return nil
			}
			call := func(user, path, body string, want int) string {
				t.Helper()
				method := "POST"
				if body == "" {
					method = "GET"
				}
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", localOrigin)
				r.AddCookie(&http.Cookie{Name: cookieName, Value: user})
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s got %d want %d %s", path, w.Code, want, w.Body.String())
				}
				return w.Body.String()
			}
			const history = "/api/admin/batches?scope=jobs"
			const form = "action=hold-job&batch=jobs&job=1.1-5:2&job=2&job=3&job=4&job=5&job=6"
			preview := func() string {
				var p struct {
					Items        []jobBatchItem
					Confirmation string
				}
				if err := json.Unmarshal([]byte(call("alice", adminPreviewPath, form, 200)), &p); err != nil || len(p.Items) != 6 || p.Confirmation == "" || p.Items[0].Plan.TaskCount != 3 || p.Items[3].State != "jobBatchSkipped" || p.Items[4].State != "jobBatchSkipped" {
					t.Fatal(p, err)
				}
				return form + "&confirmation=" + url.QueryEscape(p.Confirmation)
			}
			call("bob", adminPreviewPath, form, 403)
			call("alice", adminPreviewPath, form+"&job=1.2", 400)
			call("alice", adminPreviewPath, strings.Replace(form, "hold-job", "cancel-job", 1), 400)
			call("alice", adminPreviewPath, strings.Replace(form, "hold-job", "set-job-priority", 1), 400)
			call("alice", adminPreviewPath, form+"&job=7.all", 400)
			stale := preview()
			changed = true
			call("alice", adminConfirmPath, stale, 409)
			changed = false
			call("alice", adminConfirmPath, strings.Replace(preview(), "hold-job", "release-job", 1), 409)
			ticket := preview()
			if len(calls) != 0 {
				t.Fatal(calls)
			}
			var report batchReport
			if err = json.Unmarshal([]byte(call("alice", adminConfirmPath, ticket, 202)), &report); err != nil || report.Scope != "jobs" {
				t.Fatal(report, err)
			}
			call("alice", adminConfirmPath, ticket, 409)
			deadline := time.Now().Add(10 * time.Second)
			for {
				var reports []batchReport
				if err = json.Unmarshal([]byte(call("alice", history, "", 200)), &reports); err != nil || len(reports) != 1 {
					t.Fatal(err, reports)
				}
				report = reports[0]
				if report.Finished {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal(report)
				}
				time.Sleep(20 * time.Millisecond)
			}
			for key, want := range map[string]string{"1.1-5:2": "auditSuccess", "2": "jobActionChanged", "3": "jobBatchUncertain", "4": "jobBatchSkipped", "5": "jobBatchSkipped", "6": "auditSuccess"} {
				if report.Results[key] != want {
					t.Fatal(report)
				}
			}
			mu.Lock()
			if strings.Join(calls, ",") != "hold-job 1.1-5:2,hold-job 3,hold-job 6" {
				t.Fatal(calls)
			}
			mu.Unlock()
			var auditCount int
			if err := store.db.QueryRow("SELECT COUNT(*) FROM ageui_audit WHERE cluster_id=$1 AND subsequent=$2 AND action='hold-job.confirm'", store.cluster, report.ID).Scan(&auditCount); err != nil || auditCount != 4 {
				t.Fatal(auditCount, err)
			}
			if strings.TrimSpace(call("carol", history, "", 200)) != "[]" {
				t.Fatal("cross-user history")
			}
			a.admin.queueChanges = true
			if strings.TrimSpace(call("alice", "/api/admin/batches", "", 200)) != "[]" {
				t.Fatal("job history exposed to node batch reader")
			}
			call("bob", history, "", 403)
			var cancellation struct {
				Items        []jobBatchItem
				Confirmation string
			}
			cancelForm := "action=cancel-job&batch=jobs&reason=maintenance&job=1.1-5:2"
			if err := json.Unmarshal([]byte(call("alice", adminPreviewPath, cancelForm, 200)), &cancellation); err != nil || len(cancellation.Items) != 1 || cancellation.Confirmation == "" {
				t.Fatal(err, cancellation)
			}
			call("alice", adminConfirmPath, strings.Replace(cancelForm, "maintenance", "other", 1)+"&confirmation="+cancellation.Confirmation, 409)
			entry := auditEntry{User: "alice"}
			item := cancellation.Items[0]
			if got := a.runJobBatchItem(t.Context(), &entry, "expired", item); got != "accessDenied" {
				t.Fatal(got)
			}
			a.jobActions.Store(1, struct{}{})
			if got := a.runJobBatchItem(t.Context(), &entry, "alice", item); got != "jobBatchSkipped" {
				t.Fatal(got)
			}
			a.jobActions.Delete(1)
			if got := a.runJobBatchItem(t.Context(), &entry, "alice", item); got != "auditSuccess" {
				t.Fatal(got)
			}
			page, err := store.inbox(t.Context(), "bob", "jobs", "", "", 0, false)
			if err != nil || len(page.Items) != 1 || !strings.Contains(string(page.Items[0].Details), "maintenance") || !strings.Contains(string(page.Items[0].Details), "1-5:2") {
				t.Fatal(page, err)
			}

		})
	}
}

func TestAdminActionsJobBatchLimit(t *testing.T) {
	form := url.Values{"action": {"hold-job"}, "batch": {"jobs"}}
	for i := 1; i <= 64; i++ {
		form.Add("job", fmt.Sprint(i))
	}
	if _, ok := parseJobBatch(form, false); !ok {
		t.Fatal("64 jobs rejected")
	}
	form.Add("job", "65")
	if _, ok := parseJobBatch(form, false); ok {
		t.Fatal("accepted oversized batch")
	}
}
