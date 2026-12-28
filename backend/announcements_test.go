package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAnnouncements(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, clusterID: fmt.Sprint(time.Now().UnixNano()), sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN")}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("requires disposable PostgreSQL")
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			s, err := openJobShares(cfg)
			must(err)
			defer s.db.Close()
			if s.postgres {
				must(s.initAppRoles(ctx))
			}
			must(s.initNotifications(ctx))
			for _, owner := range []string{"alice", "bob"} {
				_, err = s.inboxPreferences(ctx, owner)
				must(err)
			}
			_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_notification_preferences(cluster_id,owner,address,source,preferences,updated) VALUES($1,'alice','alice@example.org','ldap','{"announcements":true,"language":"en"}',1)`, s.cluster)
			must(err)
			a := &application{shares: s, queues: []string{"gpu.q"}, origin: localOrigin, adminUsers: map[string]bool{"root": true}, mailer: &mailer{}}
			a.roles.Store(&gridRoles{managers: map[string]bool{}, operators: map[string]bool{"bob": true}})
			request := func(owner, path, body string, want int) string {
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
			const admin = "/api/admin/announcements"
			const own = "/api/announcements"
			request("", admin, "", 401)
			request("bob", admin, "", 403)
			request("alice", admin, "{}", 403)
			request("root", admin, `{"action":"save"}`, 400)
			now := time.Now().Unix()
			body := fmt.Sprintf(`{"action":"save","title":"GPU","body":"Maintenance","audience":"queues","targets":["gpu.q"],"level":"error","email":true,"starts":%d,"ends":%d}`, now-10, now+3600)
			request("root", admin, body, 200)
			q := "gpu.q@node"
			x := clusterSnapshot{JobsAt: time.Now(), Jobs: map[string][]job{"alice": {{Queue: &q}}}}
			must(a.publishAnnouncements(ctx, x, now-30))
			if strings.Contains(request("alice", own, "", 200), "GPU") {
				t.Fatal("early announcement")
			}
			for range 2 {
				must(a.publishAnnouncements(ctx, x, now))
			}
			var list []announcement
			must(json.Unmarshal([]byte(request("alice", own, "", 200)), &list))
			if len(list) != 1 || !list[0].Banner || !list[0].Require || len(list[0].Targets) != 0 {
				t.Fatal(list)
			}
			n := list[0]
			if strings.Contains(request("bob", own, "", 200), "GPU") {
				t.Fatal("wrong owner")
			}
			var d delivery
			must(s.db.QueryRowContext(ctx, "SELECT owner,subscription FROM ageui_notification_queue WHERE cluster_id=$1", s.cluster).Scan(&d.owner, &d.fingerprint))
			valid, err := a.validAnnouncementMail(ctx, d, now)
			must(err)
			if !valid {
				t.Fatal("expected current delivery")
			}
			ack := fmt.Sprintf(`{"action":"ack","revision":%q}`, n.Revision)
			request("bob", own, ack, 409)
			request("alice", own, ack, 200)
			request("alice", own, ack, 200)
			valid, err = a.validAnnouncementMail(ctx, d, now)
			must(err)
			if valid {
				t.Fatal("delivery after acknowledgement")
			}
			r, err := s.receipts(ctx, n.Revision)
			must(err)
			if len(r) != 1 || r[0].Acknowledged == 0 || r[0].Seen == 0 {
				t.Fatal(r)
			}
			var count int
			must(s.db.QueryRow("SELECT count(*) FROM ageui_notification_queue WHERE cluster_id=$1", s.cluster).Scan(&count))
			if count != 1 {
				t.Fatal("email count", count)
			}
			edit := fmt.Sprintf(`{"id":%q,"revision":%q,`, n.ID, n.Revision) + strings.Replace(body[1:], `"queues","targets":["gpu.q"]`, `"roles","targets":["operator"]`, 1)
			request("root", admin, edit, 200)
			request("root", admin, edit, 409)
			must(a.publishAnnouncements(ctx, x, now))
			request("alice", own, ack, 409)
			must(json.Unmarshal([]byte(request("bob", own, "", 200)), &list))
			if len(list) != 1 || list[0].Acknowledged != 0 {
				t.Fatal(list)
			}
			request("root", admin, fmt.Sprintf(`{"action":"finish","id":%q,"revision":%q}`, n.ID, list[0].Revision), 200)
			if strings.Contains(request("bob", own, "", 200), "GPU") {
				t.Fatal("ended announcement")
			}
			if got := request("root", admin+"?audience=roles&target=operator", "", 200); strings.TrimSpace(got) != `["bob"]` {
				t.Fatal(got)
			}
			all := strings.Replace(body, `"queues","targets":["gpu.q"]`, `"all","targets":[]`, 1)
			request("root", admin, all, 200)
			must(a.publishAnnouncements(ctx, x, now))
			_, err = s.inboxPreferences(ctx, "newuser")
			must(err)
			if !strings.Contains(request("newuser", own, "", 200), "GPU") {
				t.Fatal("missing global announcement")
			}
			items, err := s.announcements(ctx, "newuser", now+3700)
			must(err)
			if len(items) != 0 {
				t.Fatal("expired announcement")
			}

		})
	}
}
