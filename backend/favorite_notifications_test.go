package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFavoriteNotifications(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("favorite-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			for _, init := range []func() error{func() error { return s.ensureInbox(ctx) }, func() error { return s.ensureFavorites(ctx) }, func() error { return s.initNotifications(ctx) }} {
				if err := init(); err != nil {
					t.Fatal(err)
				}
			}
			for _, table := range []string{"ageui_incidents", "ageui_inbox_groups", "ageui_inbox", "ageui_favorites", "ageui_inbox_preferences", "ageui_notification_preferences", "ageui_notification_queue", "ageui_cluster_events", "ageui_event_context"} {
				defer s.db.Exec("DELETE FROM "+table+" WHERE cluster_id=$1", s.cluster)
			}
			exec := func(q string) {
				t.Helper()
				if _, err := s.db.Exec(q, s.cluster); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO ageui_favorites VALUES ($1,'alice','node','n.example.org'),($1,'alice','queue','batch'),($1,'bob','queue','batch'),($1,'other','node','n.other')`)
			exec(`INSERT INTO ageui_inbox_preferences VALUES ($1,'alice','{"favoriteNodeLoad":true,"favoriteNodeSlots":true,"favoriteQueueState":true,"favoriteNodeAvailability":true}',1),($1,'other','{"favoriteNodeSlots":true}',1)`)
			exec(`INSERT INTO ageui_notification_preferences VALUES ($1,'alice','alice@example.org','ldap','{"favoriteQueueState":true,"favoriteQueueSlots":true,"language":"ru"}',1)`)
			a := application{shares: s, mailer: &mailer{}, origin: "https://age.test"}
			feed := eventFeed{db: s.db, cluster: s.cluster, notify: a.notifyFavorites}
			at := time.Now()
			poll := func(slots int, state string) {
				at = at.Add(time.Second)
				feed.observe(ctx, at, "qhost", []nodeStatus{{Name: "n.example.org", Queues: []nodeQueue{{Name: "batch", State: &state, Total: &slots}}}}, nil)
			}
			check := func(owner string, count int) inboxPage {
				t.Helper()
				p, err := s.inbox(ctx, owner, "", "", "", 0, false)
				if err != nil || p.Unread != count {
					t.Fatal(owner, p, err)
				}
				return p
			}
			poll(8, "")
			check("alice", 0)
			poll(12, "a")
			poll(12, "a")
			page := check("alice", 2)
			if page.Items[0].Kind != "load_alarm" || page.Items[0].Category != "node" || page.Items[1].Kind != "slots_changed" {
				t.Fatal(page)
			}
			check("bob", 0)
			check("other", 0)
			var body string
			if err = s.db.QueryRow("SELECT body FROM ageui_notification_queue WHERE cluster_id=$1 AND owner='alice'", s.cluster).Scan(&body); err != nil || !strings.Contains(body, "/?queue=batch") || !strings.Contains(body, "8 → 12") || !strings.Contains(body, "Состояние очереди изменилось") {
				t.Fatal(body, err)
			}
			a.mailer = nil
			incidentID := page.Items[0].ID
			exec(`UPDATE ageui_inbox SET is_read=TRUE WHERE cluster_id=$1`)
			poll(12, "au")
			check("alice", 0)
			// A fresh worker has no local event history, but continues the open incident.
			feed = eventFeed{db: s.db, cluster: s.cluster, notify: a.notifyFavorites}
			poll(12, "a")
			check("alice", 0)
			at = at.Add(30 * time.Minute)
			poll(12, "a")
			if p := check("alice", 1); p.Items[0].ID != incidentID {
				t.Fatal("duplicate reminder")
			}
			exec(`UPDATE ageui_inbox SET is_read=TRUE WHERE cluster_id=$1`)
			poll(12, "")
			recovered := check("alice", 1).Items[0]
			if recovered.ID != incidentID || recovered.Severity != "recovery" || !strings.Contains(string(recovered.Details), "- → a → au → a → -") {
				t.Fatal(string(recovered.Details))
			}
			poll(12, "u")
			poll(12, "")
			check("alice", 1)
			poll(12, "u")
			poll(12, "u")
			if p, err := s.inbox(ctx, "alice", "node", "error", "", 0, false); err != nil || len(p.Items) != 1 || p.Items[0].Kind != "node_unreachable" {
				t.Fatal(p, err)
			}
			poll(12, "")
			if p, err := s.inbox(ctx, "alice", "node", "recovery", "", 0, false); err != nil || len(p.Items) != 2 || p.Items[0].Kind != "node_reachable" {
				t.Fatal(p, err)
			}
			exec(`DELETE FROM ageui_favorites WHERE cluster_id=$1 AND kind='node'`)
			poll(16, "d")
			poll(16, "d")
			if check("alice", 3).Items[0].Category != "queue" {
				t.Fatal("queue state")
			}
			exec(`DELETE FROM ageui_favorites WHERE cluster_id=$1`)
			poll(20, "")
			check("alice", 3)
		})
	}
}
