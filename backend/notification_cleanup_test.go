package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestNotificationRetention(t *testing.T) {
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
			for _, table := range []string{"ageui_inbox", "ageui_incidents"} {
				defer s.db.Exec("DELETE FROM "+table+" WHERE cluster_id=$1", s.cluster)
			}
			c := notificationRetention{30, 90, 2, time.Hour}
			a := application{shares: s}
			m := a.initMonitoring(backendConfig{metrics: cfg, retention: c})
			now := time.Now()
			add := func(owner string, days int, read bool) int64 {
				var id int64
				if err := s.db.QueryRow(`INSERT INTO ageui_inbox(cluster_id,owner,category,severity,kind,job_id,submitted,created,is_read)
 VALUES($1,$2,'jobs','info','test',0,0,$3,$4) RETURNING id`, s.cluster, owner, now.Unix()-86400*int64(days), read).Scan(&id); err != nil {
					t.Fatal(err)
				}
				return id
			}
			add("alice", 30, true)
			add("alice", 90, false)
			keep := []int64{add("alice", 89, false), add("bob", 2, false), add("bob", 1, false)}
			add("bob", 0, true)
			active := map[string]incident{}
			for i := range 3 {
				id := add("private-user", 120, true)
				active[fmt.Sprint(i)] = incident{Item: id}
				keep = append(keep, id)
			}
			raw, _ := json.Marshal(active)
			if _, err = s.db.Exec("INSERT INTO ageui_incidents VALUES($1,'inbox',$2)", s.cluster, string(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<501)
 INSERT INTO ageui_inbox(cluster_id,owner,category,severity,kind,job_id,submitted,created)
 SELECT $1,'old','jobs','info','test',0,0,1 FROM seq`, s.cluster); err != nil {
				t.Fatal(err)
			}
			if err = s.cleanupNotifications(ctx, c, now); err != nil {
				t.Fatal(err)
			}
			var count int
			if err = s.db.QueryRow("SELECT COUNT(*) FROM ageui_inbox WHERE cluster_id=$1", s.cluster).Scan(&count); err != nil || count != len(keep) {
				t.Fatalf("remaining %d: %v", count, err)
			}
			for _, id := range keep {
				if err = s.db.QueryRow("SELECT 1 FROM ageui_inbox WHERE id=$1", id).Scan(&count); err != nil {
					t.Fatal(id, err)
				}
			}
			a.sampleNotifications(ctx)
			for k, v := range map[string]int{"cleanup_total": 504, "unread": 3, "incidents_active": 3, "sample_success": 1, "cleanup_interval_seconds": 3600} {
				requireMetrics(t, m, fmt.Sprintf("ageui_notifications_%s{cluster=%q} %d", k, s.cluster, v))
			}
			if _, err = s.db.Exec("UPDATE ageui_incidents SET snapshot='{}' WHERE cluster_id=$1", s.cluster); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE ageui_inbox SET updated=$1 WHERE id=$2", now.Unix(), keep[3]); err != nil {
				t.Fatal(err)
			}
			if err = s.cleanupNotifications(ctx, c, now); err != nil {
				t.Fatal(err)
			}
			requireMetrics(t, m, fmt.Sprintf("ageui_notifications_cleanup_total{cluster=%q} 506", s.cluster))
		})
	}
}

func TestNotificationRetentionConfig(t *testing.T) {
	t.Setenv("AGEUI_NOTIFICATIONS_READ_DAYS", "12")
	t.Setenv("AGEUI_NOTIFICATIONS_UNREAD_DAYS", "45")
	t.Setenv("AGEUI_NOTIFICATIONS_MAX_PER_USER", "50")
	t.Setenv("AGEUI_NOTIFICATIONS_CLEANUP_INTERVAL", "2h")
	cfg, err := parseBackendConfig(flag.NewFlagSet("", flag.ContinueOnError), []string{"-notifications-read-days", "14"})
	if err != nil || cfg.retention != (notificationRetention{14, 45, 50, 2 * time.Hour}) {
		t.Fatalf("%+v %v", cfg.retention, err)
	}
	for _, arg := range []string{"-notifications-read-days=0", "-notifications-max-per-user=-1", "-notifications-cleanup-interval=1s"} {
		if _, err := parseBackendConfig(flag.NewFlagSet("", flag.ContinueOnError), []string{arg}); err == nil {
			t.Error(arg)
		}
	}
}

func TestNotificationRetentionLegacyIDs(t *testing.T) {
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/old.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	ctx := t.Context()
	if _, err = s.db.Exec(`CREATE TABLE ageui_inbox (
 id INTEGER PRIMARY KEY,cluster_id TEXT,owner TEXT,category TEXT,severity TEXT,kind TEXT,
 job_id INTEGER,submitted INTEGER,created INTEGER,is_read BOOLEAN);
 INSERT INTO ageui_inbox VALUES(42,'test','alice','jobs','info','test',0,0,1,FALSE)`); err != nil {
		t.Fatal(err)
	}
	if err = s.ensureInbox(ctx); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err = s.db.QueryRow("SELECT id FROM ageui_inbox WHERE owner='alice'").Scan(&id); err != nil || id != 42 {
		t.Fatal(id, err)
	}
	if err = s.cleanupNotifications(ctx, notificationRetention{30, 90, 1000, time.Hour}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.addInbox(ctx, "alice", inboxItem{Category: "jobs", Severity: "info", Kind: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow("SELECT MIN(id) FROM ageui_inbox").Scan(&id); err != nil || id <= 42 {
		t.Fatal(id, err)
	}
}
