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
