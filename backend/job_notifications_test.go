package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestNotificationTransitions(t *testing.T) {
	w := notificationWatcher{}
	cache := &jobCache{updatedAt: time.Now(), byOwner: map[string][]job{"bob": {{ID: 2, Status: "error"}}}}
	subs := map[string]subscription{"alice": {jobNotifications: jobNotifications{Started: true, ErrorState: true, WaitMinutes: 1, RunMinutes: 2}}}
	check := func(now int64, status, want string) {
		t.Helper()
		cache.byOwner["alice"] = []job{{ID: 7, Status: status, SubmittedAt: 100, StartedAt: 200}, {ID: 7, Status: status, SubmittedAt: 100, StartedAt: 200}}
		mail := make(jobMail)
		w.activeJobs(cache, subs, now, mail)
		if want == "" {
			if len(mail) != 0 {
				t.Fatal("unexpected notification", mail)
			}
			return
		}
		if len(mail) != 1 || mail["alice"] == nil || mail["alice"].count != 1 || !strings.Contains(mail["alice"].render("", "", "", "", time.UTC), want) {
			t.Fatalf("expected %s, got %v", want, mail)
		}
	}
	check(101, "pending", "")
	check(160, "pending", "waiting")
	check(161, "pending", "")
	check(170, "error", "Eqw")
	check(171, "error", "")
	check(180, "pending", "waiting")
	check(190, "error", "Eqw")
	check(200, "running", "started")
	check(210, "suspended", "")
	check(215, "running", "")
	check(320, "running", "running for")
	check(321, "running", "")
}

func TestNotificationAccounting(t *testing.T) {
	path := t.TempDir() + "/accounting"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	w := notificationWatcher{since: 100}
	subs := map[string]subscription{"alice": {jobNotifications: jobNotifications{Succeeded: true, Failed: true}, updated: 110}}
	poll := func(data string) string {
		t.Helper()
		if _, err := file.WriteString(data); err != nil {
			t.Fatal(err)
		}
		mail := make(jobMail)
		if err := w.completions(t.Context(), path, subs, mail); err != nil {
			t.Fatal(err)
		}
		if len(mail) == 0 {
			return ""
		}
		if len(mail) != 1 || mail["alice"] == nil {
			t.Fatal("wrong owner")
		}
		return mail["alice"].render("", "", "", "", time.UTC)
	}
	const line = "q:n:g:alice:task:42:a:0:1:2:120:0:0:12"
	if poll(line+"\n") != "" || poll(strings.Replace(line, "alice", "bob", 1)+"\n"+strings.Replace(line, "120", "105", 1)+"\n"+line) != "" {
		t.Fatal("old, foreign or incomplete record")
	}
	if got := poll("\n"); !strings.Contains(got, "Job #42: completed successfully") {
		t.Fatal(got)
	}
	if poll("") != "" {
		t.Fatal("duplicate completion")
	}
	if got := poll(strings.Replace(line, ":0:0:12", ":0:9:12", 1) + "\n"); !strings.Contains(got, "exit status=9") {
		t.Fatal(got)
	}
	if got := poll(strings.Repeat(line+"\n", 100)); !strings.Contains(got, "50 more events") {
		t.Fatal("unbounded batch")
	}
}

func TestNotificationDeliveryChannels(t *testing.T) {
	ctx := t.Context()
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/channels.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if err = s.initNotifications(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO ageui_notification_preferences VALUES ('test','alice','alice@example.org','ldap','{"language":"ru","held":true,"suspended":true,"resumed":true,"actions":true}',1)`); err != nil {
		t.Fatal(err)
	}
	a := application{shares: s, mailer: &mailer{}}
	subs, err := s.subscriptions(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	cache := &jobCache{updatedAt: time.Now(), byOwner: map[string][]job{}}
	var watcher notificationWatcher
	mail := make(jobMail)
	for _, state := range []string{"pending", "held", "held", "running", "suspended", "running"} {
		cache.byOwner["alice"] = []job{{ID: 7, Status: state}}
		watcher.activeJobs(cache, subs, 1, mail)
	}
	if mail["alice"] == nil || mail["alice"].count != 3 {
		t.Fatal(mail)
	}
	text := mail["alice"].render("test", "alice", "", "ru", time.UTC)
	for _, label := range []string{"поставлена на удержание", "приостановлена", "выполнение возобновлено"} {
		if !strings.Contains(text, label) {
			t.Fatal(text)
		}
	}
	item := inboxItem{Category: "jobs", Kind: "resume", Job: 7, Severity: "info"}
	a.notifyJobAction(ctx, "alice", item, "sample")
	var body string
	if err = s.db.QueryRow("SELECT body FROM ageui_notification_queue").Scan(&body); err != nil || !strings.Contains(body, "запрос на снятие удержания принят") {
		t.Fatal(body, err)
	}
	if p, err := s.inbox(ctx, "alice", "", "", "", 0, false); err != nil || p.Unread != 0 {
		t.Fatal(p, err)
	}
	if !a.notifyJobCancellation(ctx, adminJobPlan{Action: "cancel-job", Name: "sample", Owner: "alice", ID: 8, Reason: "maintenance"}, 0) {
		t.Fatal("missing cancellation notice")
	}
	if err = s.db.QueryRow("SELECT body FROM ageui_notification_queue WHERE body LIKE '%maintenance%'").Scan(&body); err != nil || !strings.Contains(body, "Причина") {
		t.Fatal(body, err)
	}
	if _, err = s.db.Exec(`UPDATE ageui_notification_preferences SET preferences='{"failed":true}'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE ageui_inbox_preferences SET preferences='{"actions":true}'`); err != nil {
		t.Fatal(err)
	}
	a.notifyJobAction(ctx, "alice", item, "sample")
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM ageui_notification_queue").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if p, err := s.inbox(ctx, "alice", "", "", "", 0, false); err != nil || p.Unread != 2 {
		t.Fatal(p, err)
	}
}
