package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNotificationGroups(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("batch-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			if err = s.ensureInbox(ctx); err != nil {
				t.Fatal(err)
			}
			if err = s.initNotifications(ctx); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"ageui_inbox", "ageui_inbox_groups", "ageui_notification_queue", "ageui_mail_budget", "ageui_incidents"} {
				defer s.db.Exec("DELETE FROM "+table+" WHERE cluster_id=$1", s.cluster)
			}
			now := time.Now().Truncate(time.Second)
			jobs := func(i, n int, at int64) {
				b := inboxBatch{}
				for range n {
					i++
					b.add("alice", jobNotice{id: 1, submitted: 2, event: "failed", tasks: fmt.Sprint(i), exit: 9})
				}
				tx, err := workerTx(ctx, s.db)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err = s.groupJobs(ctx, tx, "alice", b["alice"], at, &noticeStats{}); err != nil {
					t.Fatal(err)
				}
				if err = tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			jobs(0, 20, now.Unix())
			jobs(20, 80, now.Unix()+59)
			page, err := s.inbox(ctx, "alice", "", "", "", 0, false)
			if err != nil || page.Unread != 1 {
				t.Fatal(page.Unread, err)
			}
			var g inboxGroup
			if err = json.Unmarshal(page.Items[0].Details, &g); err != nil || g.Count != 100 || len(g.Members) != 50 {
				t.Fatal(g.Count, len(g.Members), err)
			}
			jobs(100, 2, now.Unix()+60)
			if p, err := s.inbox(ctx, "alice", "", "", "", 0, false); err != nil || p.Unread != 2 {
				t.Fatal(err, p.Unread)
			}

			subs := map[string]subscription{"alice": {jobNotifications: jobNotifications{Succeeded: true, Failed: true}}}
			enqueue := func(id int64, event string, at time.Time) {
				mail := jobMail{}
				mail.add("alice", jobNotice{id: id, event: event})
				if err := s.enqueue(ctx, subs, mail, "", nil, at, ""); err != nil {
					t.Fatal(err)
				}
			}
			enqueue(1, "completed successfully", now)
			enqueue(2, "completed successfully", now.Add(59*time.Second))
			if _, err = s.claimDelivery(ctx, now.Add(59*time.Second)); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal(err)
			}
			now = now.Add(time.Minute)
			d, err := s.claimDelivery(ctx, now)
			if err != nil || !strings.Contains(d.body, "#1") || !strings.Contains(d.body, "#2") {
				t.Fatal(d, err)
			}
			if err = s.finishDelivery(ctx, d, time.Time{}); err != nil {
				t.Fatal(err)
			}
			for i := range mailLimit + 3 {
				enqueue(int64(100+i), "failed", now)
				d, err = s.claimDelivery(ctx, now)
				if err != nil {
					t.Fatal(i, err)
				}
				allowed, err := s.reserveMail(ctx, d, now.Unix())
				if err != nil || allowed != (i < mailLimit) {
					t.Fatal(i, allowed, err)
				}
				if allowed {
					if err = s.finishDelivery(ctx, d, time.Time{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			replica, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer replica.db.Close()
			if _, err = replica.claimDelivery(ctx, now.Add(299*time.Second)); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal(err)
			}
			d, err = replica.claimDelivery(ctx, now.Add(5*time.Minute))
			if err != nil || d.attempts != 1 || strings.Count(d.body, "failed") != 3 {
				t.Fatal(d, err)
			}
			if allowed, err := replica.reserveMail(ctx, d, now.Unix()+300); err != nil || !allowed {
				t.Fatal(allowed, err)
			}

			// Confirm one batch of unavailable nodes, then switch replicas and
			// recover them individually without losing the remaining open problems.
			owners := map[favoriteKey][]string{}
			subs["alice"] = subscription{jobNotifications: jobNotifications{favoriteNotifications: favoriteNotifications{NodeAvailability: true}}}
			sample := func(store *jobShareStore, offset int, down int) {
				t.Helper()
				var nodes []nodeStatus
				for i := range 15 {
					name := fmt.Sprintf("node-%d", i)
					owners[favoriteKey{"node", name}] = []string{"alice"}
					state := ""
					if i < down {
						state = "u"
					}
					nodes = append(nodes, nodeStatus{Name: name, Queues: []nodeQueue{{Name: "batch", State: &state}}})
				}
				if err := store.publishSnapshot(ctx, newIncidentSnapshot(now.Add(time.Duration(offset)*time.Second), nodes, nil), owners, subs, "inbox", ""); err != nil {
					t.Fatal(err)
				}
			}
			sample(s, 0, 0)
			sample(s, 30, 15)
			sample(replica, 60, 15)
			sample(replica, 90, 7)
			page, err = replica.inbox(ctx, "alice", "node", "", "", 0, false)
			if err != nil || len(page.Items) != 1 || page.Items[0].Severity != "error" {
				t.Fatal(len(page.Items), err)
			}
			if err = json.Unmarshal(page.Items[0].Details, &g); err != nil || g.Count != 15 {
				t.Fatal(g.Count, err)
			}
			id := page.Items[0].ID
			sample(s, 120, 0)
			page, err = s.inbox(ctx, "alice", "node", "", "", 0, false)
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Severity != "recovery" {
				t.Fatal("recovery", err)
			}

			// A superseded worker cannot write a snapshot or duplicate a delivery.
			if driver == "postgres" {
				s.db.SetMaxOpenConns(1)
				if _, err = s.db.Exec("CREATE TEMP TABLE ageui_ha_cluster(cluster TEXT,epoch BIGINT); INSERT INTO ageui_ha_cluster VALUES ('test',2)"); err != nil {
					t.Fatal(err)
				}
				stale := context.WithValue(ctx, termKey{}, term{cluster: "test", epoch: 1})
				if err = s.publishSnapshot(stale, newIncidentSnapshot(now, nil, nil), nil, nil, "inbox", ""); err == nil {
					t.Fatal("stale worker accepted")
				}
			}
		})
	}
}
