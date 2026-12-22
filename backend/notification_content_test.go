package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNotificationDetails(t *testing.T) {
	fields := make([]string, 56)
	fields[34], fields[36], fields[42], fields[51] = "16", "3670", "2097152", "qsub -v SECRET=private"
	n := completedNotice(historyJob{ID: 56, Submitted: 100, Started: 101, Ended: 131, ExitStatus: 137, Name: "test\r\nInjected", Queue: "compute.q", Node: "n1"}, fields)
	mail := jobMail{}
	mail.add("alice", n)
	body := mail["alice"].render("test", "alice", "https://ui.example.org", "ru", time.FixedZone("MSK", 10800))
	for _, part := range []string{"Задача #56", "test  Injected", "Слоты: 16", "CPU: 01:01:10", "00:00:30", "2.00 MiB", "SIGKILL", "03:01:41 +0300", "https://ui.example.org/?job=56&submitted=100&completed=1"} {
		if !strings.Contains(body, part) {
			t.Fatal(part, body)
		}
	}
	if strings.Contains(body, "SECRET") || strings.Contains(body, "\nInjected") {
		t.Fatal("unexpected data", body)
	}
}

func TestArrayNotifications(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("array-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			ctx := t.Context()
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			if err = s.initNotifications(ctx); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"preferences", "checkpoint", "queue", "arrays"} {
				defer func() { s.db.Exec("DELETE FROM ageui_notification_"+table+" WHERE cluster_id=$1", s.cluster) }()
			}
			if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ($1,'alice','alice@example.org','ldap','{"succeeded":true,"failed":true}',1)`, s.cluster); err != nil {
				t.Fatal(err)
			}
			f, err := os.CreateTemp(t.TempDir(), "accounting")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			now := time.Now()
			a := application{shares: s, jobs: &jobCache{}, accountingFile: f.Name()}
			a.pollNotifications(ctx, &notificationWatcher{})
			record := func(task, exit, submitted int, command string) {
				cols := make([]string, 56)
				cols[3], cols[4], cols[5] = "alice", "simulation", "42"
				cols[8], cols[9], cols[10] = fmt.Sprint(submitted), "200", fmt.Sprint(now.Unix())
				cols[11], cols[12], cols[35], cols[36], cols[42], cols[51] = "0", fmt.Sprint(exit), fmt.Sprint(task), "60", "1048576", command
				if _, err := fmt.Fprintln(f, strings.Join(cols, ":")); err != nil {
					t.Fatal(err)
				}
			}
			check := func(want ...string) {
				t.Helper()
				a.pollNotifications(ctx, &notificationWatcher{})
				d, err := s.claimDelivery(ctx, time.Now().Add(time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Count(d.body, "Array #42") != 1 {
					t.Fatal(d.body)
				}
				for _, v := range want {
					if !strings.Contains(d.body, v) {
						t.Fatal(v, d.body)
					}
				}
				if err = s.finishDelivery(ctx, d, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			const cmd = "qsub -t 1-5\xff2 test.sh"
			record(1, 0, 100, cmd)
			record(3, 9, 100, cmd)
			check("Progress: 2 / 3", "Failed task IDs: 3", "CPU: 00:02:00")
			record(3, 9, 100, cmd)
			record(5, 0, 100, cmd)
			check("all expected tasks reported", "Progress: 3 / 3", "Failed tasks: 1", "Successful tasks: 2", "CPU: 00:03:00")
			record(1, 0, 101, cmd)
			check("Progress: 1 / 3")
			record(10, 0, 102, "qsub test.sh")
			record(11, 1, 102, "qsub test.sh")
			check("task results in this update", "Failed task IDs: 11", "Successful tasks: 1")
		})
	}
}

func TestNotificationRangeAndLanguage(t *testing.T) {
	for _, cmd := range []string{"qsub -t 1-3:0 test", "qsub -t 3-1 test", "qsub -t 1-99999999 test", "qsub script.sh -t 1-10", "qsub -t a-b test", "qsub -- -t 1-3"} {
		if r := submittedRange(cmd); r.total != 0 {
			t.Fatal(cmd, r)
		}
	}
	if r := submittedRange("/opt/bin/qsub -cwd -q batch -pe mpi 2 -t 3-9:2 run"); r.first != 3 || r.step != 2 || r.total != 4 {
		t.Fatal(r)
	}
	for lang, labels := range notificationTranslations {
		for key := range notificationTranslations["ru"] {
			if labels[key] == "" {
				t.Fatal(lang, key)
			}
		}
	}
}
