package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
			confirm := false
			call := func(action string, want int) []maintenance {
				t.Helper()
				body, _ := json.Marshal(struct {
					maintenance
					Action  string `json:"action"`
					Confirm bool   `json:"confirm"`
				}{m, action, confirm})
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
			// Existing P8.1 data used the full node name as reservation.
			if _, err = s.db.ExecContext(ctx, "UPDATE ageui_maintenance SET reservation=$1 WHERE cluster_id=$2", m.Node, s.cluster); err != nil {
				t.Fatal(err)
			}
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
			// A group has one announcement, independent progress and a common end.
			host := func(name string) string {
				return `<host name="` + name + `"><queue name="a.q"><queuevalue name="slots_used">3</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string"></queuevalue><job/></queue><queue name="b.q"><queuevalue name="slots_used">0</queuevalue><queuevalue name="slots">16</queuevalue><queuevalue name="state_string">d</queuevalue></queue></host>`
			}
			n1, n2 := original.Node, "n2.example.org"
			write("qhost", "#!/bin/sh\necho '<qhost>"+host(n1)+host(n2)+"</qhost>'")
			m = original
			m.Targets = []maintenanceTarget{{Node: n1, Queues: []string{"b.q"}, Partial: true}, {Node: n2, Queues: []string{"a.q"}, Partial: true}}
			group := m
			call("save", 200)
			first := call("", 200)[0]
			if len(first.Targets) != 2 {
				t.Fatal(first)
			}
			m = original
			m.Node = n2
			call("save", 409)
			m.Drain, m.Start, m.End = original.End, original.End, original.End+300
			call("save", 200)
			later := call("", 200)[0]
			m = first
			m.End++
			call("save", 409)
			m = later
			call("cancel", 200)
			// Invalid input or a missing queue must not create part of a group.
			m = original
			m.Targets = []maintenanceTarget{group.Targets[0], group.Targets[0]}
			call("save", 400)
			m.Targets = []maintenanceTarget{{Node: n2, Queues: []string{"bogus.q"}, Partial: true}}
			call("save", 409)
			run := func(id string) {
				t.Helper()
				if _, err := s.db.ExecContext(ctx, "UPDATE ageui_maintenance SET due=1 WHERE cluster_id=$1 AND id=$2", s.cluster, id); err != nil {
					t.Fatal(err)
				}
				if err := a.startDue(ctx); err != nil {
					t.Fatal(err)
				}
			}
			write("log", "")
			run(first.ID)
			if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || string(log) != "-d a.q@n2.example.org\n" {
				t.Fatal(string(log), err)
			}
			if err := a.refreshDrains(ctx); err != nil {
				t.Fatal(err)
			}
			active := call("", 200)[0]
			if active.State != "active" || len(active.Targets) != 2 {
				t.Fatal(active)
			}
			free, busy := active.Targets[0].Progress, active.Targets[1].Progress
			if free == nil || !free.Disabled || free.Slots != 0 || free.Jobs != 0 || busy == nil || busy.Disabled || busy.Slots != 3 || busy.Jobs != 1 {
				t.Fatal(free, busy)
			}
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_inbox WHERE cluster_id=$1 AND kind='queues-ready'", s.cluster).Scan(&warnings); err != nil || warnings != 1 {
				t.Fatal(warnings, err)
			}
			finish := func(node string) {
				t.Helper()
				if err := s.finishDrain(ctx, adminPlan{Node: node, DrainID: first.ID}, "alice"); err != nil {
					t.Fatal(err)
				}
			}
			finish(n1)
			active = call("", 200)[0]
			if active.State != "active" || !active.Targets[0].Restored || active.Targets[1].Restored {
				t.Fatal(active)
			}
			// The second node is still draining when the adjacent window becomes due.
			m = group
			m.Drain, m.Start, m.End = original.End, original.End, original.End+300
			call("save", 200)
			next := call("", 200)[0]
			run(next.ID)
			if d, err := s.drain(ctx, n1); err != nil || d != nil {
				t.Fatal("partially claimed group", d, err)
			}
			finish(n2)
			for _, item := range call("", 200) {
				if item.ID == first.ID && item.State != "done" || item.ID == next.ID && item.State != "failed" {
					t.Fatal(item)
				}
			}
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_announcements WHERE cluster_id=$1 AND NOT finished", s.cluster).Scan(&warnings); err != nil || warnings != 0 {
				t.Fatal(warnings, err)
			}
			m = next
			for _, item := range call("", 200) {
				if item.ID == next.ID {
					m = item
				}
			}
			call("cancel", 200)
			// Reopen the store to exercise persisted deadlines.
			second, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer second.db.Close()
			// A group has one banner. Reading it does not suppress later reminders.
			m = group
			m.Drain, m.Start, m.End = now+90000, now+91000, now+92000
			m.Reminders = []int64{60, 60}
			call("save", 400)
			m.Reminders = []int64{30}
			call("save", 400)
			m.Reminders = []int64{1440, 60}
			m.Warn = m.Drain - 86400
			call("save", 400)
			m.Warn = now
			call("save", 200)
			m = call("", 200)[0]
			if len(m.Reminders) != 2 {
				t.Fatal(m)
			}
			if _, err = s.inboxPreferences(ctx, "alice"); err != nil {
				t.Fatal(err)
			}
			publish := func(at int64) []announcement {
				t.Helper()
				if err := a.publishAnnouncements(ctx, clusterSnapshot{}, at); err != nil {
					t.Fatal(err)
				}
				list, err := s.announcements(ctx, "alice", at)
				if err != nil {
					t.Fatal(err)
				}
				return list
			}
			banner := func(at int64) announcement {
				t.Helper()
				items := publish(at)
				if len(items) != 1 || items[0].ID != m.ID || !items[0].Banner {
					t.Fatal(items)
				}
				return items[0]
			}
			read := func(n announcement) {
				t.Helper()
				if err := singleChange(s.db.ExecContext(ctx, "UPDATE ageui_receipts SET seen=1 WHERE cluster_id=$1 AND revision=$2 AND owner='alice'", s.cluster, n.Revision)); err != nil {
					t.Fatal(err)
				}
			}
			initial := banner(now)
			if initial.Reminder {
				t.Fatal(initial)
			}
			read(initial)
			day, hour := m.Drain-86400, m.Drain-3600
			if early := banner(day - 1); early.Seen == 0 || early.Revision != initial.Revision {
				t.Fatal(early)
			}
			firstReminder := banner(day)
			if !firstReminder.Reminder || firstReminder.Seen != 0 || firstReminder.Revision == initial.Revision || firstReminder.Starts != day {
				t.Fatal(firstReminder)
			}
			read(firstReminder)
			if repeat := banner(day); repeat.Seen == 0 || repeat.Revision != firstReminder.Revision {
				t.Fatal(repeat)
			}
			last := banner(hour)
			if !last.Reminder || last.Seen != 0 || last.Revision == firstReminder.Revision || last.Starts != hour {
				t.Fatal(last)
			}
			call("cancel", 200)
			if list := publish(hour + 1); len(list) != 0 {
				t.Fatal(list)
			}
			// Replace the window before either reminder. Restart after both deadlines.
			m.ID, m.Revision = "", ""
			call("save", 200)
			m = call("", 200)[0]
			m.Title = "rescheduled"
			call("save", 200)
			m = call("", 200)[0]
			if err = second.ensureInbox(ctx); err != nil {
				t.Fatal(err)
			}
			a.shares = second
			if latest := banner(hour + 1); latest.Starts != hour || !latest.Reminder || latest.Title != m.Title {
				t.Fatal(latest)
			}
			call("cancel", 200)
			m.ID, m.Revision = "", ""
			call("save", 200)
			m = call("", 200)[0]
			if expired := banner(m.Drain); expired.Reminder {
				t.Fatal(expired)
			}
			call("cancel", 200)
			if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_maintenance_reminders WHERE cluster_id=$1", s.cluster).Scan(&warnings); err != nil || warnings != 0 {
				t.Fatal(warnings, err)
			}
			a.shares = s
			// Start a future group early. A stale revision must not replay it.
			m = group
			m.Drain, m.Start, m.End = now+90000, now+91000, now+92000
			m.Warn = now + 600
			m.Reminders = []int64{1440, 60}
			call("save", 200)
			m = call("", 200)[0]
			call("start", 400)
			confirm = true
			write("log", "")
			write("qmod", "#!/bin/sh\necho \"$*\" >> \"$FIXTURE/log\"\nexit 1\n")
			m.Node = "untrusted"
			m.Targets = nil
			call("start", 502)
			call("start", 409)
			m = call("", 200)[0]
			if m.State != "active" || !m.RetryPending || m.Drain > time.Now().Unix() || len(m.Reminders) != 0 || len(m.Targets) != 2 {
				t.Fatal(m)
			}
			if err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ageui_maintenance_reminders WHERE cluster_id=$1", s.cluster).Scan(&warnings); err != nil || warnings != 0 {
				t.Fatal(warnings, err)
			}
			if n := banner(time.Now().Unix()); n.Ends != m.End || n.Reminder {
				t.Fatal(n)
			}
			// A queue disabled before the original attempt is now enabled.
			// Never disable it on retry or add it to the recovery list.
			write("qhost", "#!/bin/sh\necho '<qhost>"+strings.ReplaceAll(host(n1), "state_string\">d", "state_string\">")+host(n2)+"</qhost>'")
			write("qmod", "#!/bin/sh\necho \"$*\" >> \"$FIXTURE/log\"\n")
			a.adminUsers["alice"] = false
			call("retry", 403)
			a.adminUsers["alice"] = true
			call("retry", 200)
			call("retry", 409)
			m = call("", 200)[0]
			if m.RetryPending || m.State != "active" {
				t.Fatal(m)
			}
			call("retry", 409)
			call("extend", 409)
			current := m
			m = original
			m.Drain, m.Start, m.End = current.End+300, current.End+600, current.End+1200
			m.Warn = current.End
			call("save", 200)
			following := call("", 200)[0]
			m = current
			m.End = following.Drain + 1
			call("extend", 409)
			m.End = following.Drain
			call("extend", 200)
			call("extend", 409)
			if n := banner(time.Now().Unix()); n.Ends != following.Drain {
				t.Fatal(n)
			}
			if log, err := os.ReadFile(filepath.Join(dir, "log")); err != nil || string(log) != "-d a.q@n2.example.org\n-d a.q@n2.example.org\n" {
				t.Fatal(string(log), err)
			}
			m = following
			call("cancel", 200)
			first = current
			finish(n1)
			finish(n2)
			// A failed preflight can be retried after permissions return.
			m = original
			call("save", 200)
			m = call("", 200)[0]
			a.adminUsers["alice"] = false
			run(m.ID)
			a.adminUsers["alice"] = true
			m = call("", 200)[0]
			if m.State != "failed" {
				t.Fatal(m)
			}
			call("retry", 200)
			first = call("", 200)[0]
			if first.State != "active" || first.ID != m.ID {
				t.Fatal(first)
			}
			// The end time elapsed, but the operator has not released the node.
			overdue := first
			overdue.Warn, overdue.Drain, overdue.Start, overdue.End = now-300, now-200, now-100, now-1
			raw, _ := json.Marshal(overdue)
			if err = singleChange(s.db.ExecContext(ctx, "UPDATE ageui_maintenance SET content=$1,due=$2 WHERE cluster_id=$3 AND id=$4", string(raw), overdue.Drain, s.cluster, first.ID)); err != nil {
				t.Fatal(err)
			}
			m = first
			m.End = now - 1
			call("extend", 409)
			m.End = now + 3600
			call("extend", 200)
			if d, err := s.drain(ctx, n1); err != nil || d == nil || d.ID != first.ID {
				t.Fatal("lost recovery record", d, err)
			}
			finish(n1)
			// Two connections racing to book the same window cannot both commit.
			m = original
			m.Owner = "alice"
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, store := range []*jobShareStore{s, second} {
				go func() { <-start; results <- store.schedule(ctx, m, "save") }()
			}
			close(start)
			x, y := <-results, <-results
			if !(x == nil && y == errSchedule || y == nil && x == errSchedule) {
				t.Fatal(x, y)
			}
		})
	}
}
