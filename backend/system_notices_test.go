package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestInboxSystem(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("system-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("no PostgreSQL test DSN")
			}
			store := func() *jobShareStore {
				s, err := openJobShares(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.db.Close() })
				return s
			}
			s := store()
			if s.postgres {
				if err := s.initAppRoles(ctx); err != nil {
					t.Fatal(err)
				}
			}
			replica := store()
			a := application{shares: replica, origin: localOrigin, sessionTTL: time.Hour, allowClusterJobs: true}
			for _, owner := range []string{"alice", "bob", "carol"} {
				if _, err := s.inboxPreferences(ctx, owner); err != nil {
					t.Fatal(err)
				}
			}
			for _, table := range []string{"ageui_inbox", "ageui_inbox_preferences", "ageui_system_notices"} {
				defer s.db.Exec("DELETE FROM "+table+" WHERE cluster_id=$1", s.cluster)
			}
			roles := &gridRoles{managers: map[string]bool{"carol": true}, operators: map[string]bool{"bob": true}}
			now := time.Now()
			x := systemSample{now: now, epoch: 1, initialImportID: "test-archive"}
			x.snapshot.Archive = &archiveStatus{State: "importing"}
			publish := func(store *jobShareStore, roles *gridRoles) {
				t.Helper()
				if err := (&application{shares: store}).publishSystem(ctx, x, roles); err != nil {
					t.Fatal(err)
				}
			}
			get := func(owner, q, body string) inboxPage {
				t.Helper()
				request := httptest.NewRequest("GET", "/api/notifications"+q, strings.NewReader(body))
				if body != "" {
					request.Method = "POST"
					request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				w := httptest.NewRecorder()
				a.serveInbox(w, request, owner)
				var p inboxPage
				if body != "" && w.Code == 204 {
					return p
				}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
					t.Fatalf("%d: %s", w.Code, w.Body.String())
				}
				return p
			}
			check := func(owner string, want int) {
				t.Helper()
				p := get(owner, "", "")
				if p.Unread != want || len(p.Items) != want || get(owner, "?count=1", "").Unread != want {
					t.Fatalf("%s expected %d: %+v", owner, want, p)
				}
			}
			publish(s, roles)
			x.epoch = 2
			x.snapshot.JobsStale = true
			x.snapshot.Nodes.Stale = true
			x.snapshot.SlotsStale = true
			x.snapshot.Archive.State = "error"
			x.dbFailed = true
			x.tlsExpiry = now.Add(24 * time.Hour)
			bad := providerState{Status: "unavailable", CheckedAt: now}
			x.snapshot.Providers = providerSnapshot{LDAP: bad, OIDC: bad, SMTP: bad}
			publish(replica, nil)
			check("carol", 0)
			publish(s, roles)
			publish(replica, roles)
			a.roles.Store(roles)
			check("alice", 0)
			check("bob", 12)
			check("carol", 13)
			check("outsider", 0)
			if len(get("alice", "?category=admin&role=manager", "").Items) != 0 {
				t.Fatal("role spoofed")
			}
			if len(get("bob", "?category=manager", "").Items) != 0 {
				t.Fatal("certificate disclosed")
			}
			// Demotion applies to old pages, badge, filter, single and bulk reads.
			manager := get("carol", "?category=manager", "")
			if len(manager.Items) != 1 || manager.Items[0].Kind != "tls" {
				t.Fatal(manager)
			}
			a.roles.Store(nil)
			check("carol", 0)
			get("carol", "", fmt.Sprintf("id=%d", manager.Items[0].ID))
			get("carol", "", fmt.Sprintf("through=%d", manager.Latest))
			a.roles.Store(roles)
			if p := get("carol", "?state=unread", ""); p.Unread != 13 || len(p.Items) != 13 {
				t.Fatal(p)
			}
			x.now = now.Add(time.Minute)
			x.snapshot = clusterSnapshot{JobsAt: x.now, SlotsAt: &x.now, Nodes: nodeStatusSnapshot{UpdatedAt: &x.now}, Archive: &archiveStatus{State: "ready"}}
			good := providerState{Status: "available", CheckedAt: x.now}
			x.snapshot.Providers = providerSnapshot{LDAP: good, OIDC: good, SMTP: good}
			x.dbFailed = false
			x.inboxOutage = now.Unix()
			x.tlsExpiry = now.Add(90 * 24 * time.Hour)
			publish(replica, roles)
			publish(s, roles)
			check("alice", 0)
			var count int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM ageui_inbox WHERE cluster_id=$1 AND owner='alice'", s.cluster).Scan(&count); err != nil || count != 0 {
				t.Fatalf("system notices stored for regular user: %d, %v", count, err)
			}
			a.roles.Store(&gridRoles{managers: roles.managers, operators: map[string]bool{}})
			check("bob", 0)
			if p := get("bob", "?category=data", ""); len(p.Items) != 0 || p.Latest != 0 {
				t.Fatal(p)
			}
			a.roles.Store(roles)
			if p := get("bob", "?severity=recovery", ""); len(p.Items) != 12 {
				t.Fatal(p)
			}
			if p := get("bob", "?category=data&severity=info", ""); len(p.Items) != 1 || p.Items[0].Kind != "import_complete" {
				t.Fatal(p)
			}
		})
	}
}

func TestInboxSystemThresholds(t *testing.T) {
	now := time.Now()
	x := systemSample{now: now, snapshot: clusterSnapshot{JobsAt: now.Add(-3 * jobsRefreshInterval), Archive: &archiveStatus{State: "ready"}, Providers: providerSnapshot{SMTPExpiry: now.Add(time.Hour).Unix()}}}
	var state systemState
	state.observe(x)
	if len(state.Pending) != 2 || state.Pending["jobs"].Severity != "warning" || state.Pending["smtp_tls"].Category != "manager" {
		t.Fatal(state)
	}
	clear(state.Pending)
	x.now = now.Add(2 * time.Hour)
	state.observe(x)
	if len(state.Pending) != 1 || state.Pending["smtp_tls"].Severity != "error" {
		t.Fatal(state)
	}
}

func TestInboxSystemArchiveRebuild(t *testing.T) {
	ctx := t.Context()
	source := t.TempDir() + "/accounting"
	if err := os.WriteFile(source, []byte("# empty\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var state systemState
	first := t.TempDir()
	for i, dir := range []string{first, first, t.TempDir()} {
		ar, err := openHistoryArchive(ctx, metricsConfig{driver: "none", clusterID: "test"}, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = ar.importAccounting(ctx, source); err != nil {
			t.Fatal(err)
		}
		ar.db.Close()
		x := systemSample{now: time.Now(), initialImportID: ar.initialImportID, snapshot: clusterSnapshot{Archive: ar.currentStatus()}}
		state.observe(x)
		if _, ok := state.Pending["import_complete"]; ok != (i != 1) {
			t.Fatalf("import %d: %+v", i, state)
		}
		clear(state.Pending)
		state.observe(x)
		if len(state.Pending) > 0 {
			t.Fatal("repeated completion")
		}
	}
}

func TestPermissionServiceDelivery(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			cfg := metricsConfig{driver: driver, sqlitePath: t.TempDir() + "/test.db", postgresDSN: os.Getenv("AGEUI_TEST_POSTGRES_DSN"), clusterID: fmt.Sprintf("notice-access-%d", time.Now().UnixNano())}
			if driver == "postgres" && cfg.postgresDSN == "" {
				t.Skip("requires disposable PostgreSQL")
			}
			s, err := openJobShares(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.db.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			exec := func(q string) { t.Helper(); _, err := s.db.Exec(q, s.cluster); must(err) }
			a := application{shares: s, mailer: &mailer{}, adminUsers: map[string]bool{"alice": true}}
			roles := &gridRoles{managers: map[string]bool{}, operators: map[string]bool{"alice": true}}
			a.roles.Store(roles)
			if s.postgres {
				must(s.initAppRoles(ctx))
				defer s.db.Exec("DELETE FROM ageui_role_permissions WHERE cluster_id=$1", s.cluster)
				defer s.db.Exec("DELETE FROM ageui_user_roles WHERE cluster_id=$1", s.cluster)
				exec(`INSERT INTO ageui_role_permissions VALUES ($1,'operator','notifications.infrastructure',false),($1,'administrator','notifications.certificates',true)`)
				exec(`INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by) VALUES ($1,'bob','administrator','test')`)
				defer s.db.Exec("DELETE FROM ageui_custom_roles WHERE cluster_id=$1", s.cluster)
				defer s.db.Exec("DELETE FROM ageui_custom_permissions WHERE cluster_id=$1", s.cluster)
				defer s.db.Exec("DELETE FROM ageui_custom_members WHERE cluster_id=$1", s.cluster)
				exec(`INSERT INTO ageui_custom_roles VALUES ($1,'reviewer')`)
				exec(`INSERT INTO ageui_custom_permissions VALUES ($1,'reviewer','notifications.certificates',true)`)
				exec(`INSERT INTO ageui_custom_members(cluster_id,username,role,granted_by) VALUES ($1,'carol','reviewer','test')`)
				a.permissions = &permissionCache{store: s}
				must(a.permissions.refresh(ctx))
			}
			must(s.initNotifications(ctx))
			for _, owner := range []string{"alice", "bob", "carol"} {
				_, err := s.inboxPreferences(ctx, owner)
				must(err)
			}
			for _, table := range []string{"inbox", "inbox_preferences", "notification_preferences", "notification_queue", "system_notices"} {
				defer s.db.Exec("DELETE FROM ageui_"+table+" WHERE cluster_id=$1", s.cluster)
			}
			exec(`UPDATE ageui_inbox_preferences SET preferences='{"serviceData":false}' WHERE cluster_id=$1 AND owner='alice'`)
			exec(`INSERT INTO ageui_notification_preferences VALUES ($1,'alice','alice@example.org','ldap','{"serviceData":true,"language":"ru"}',1)`)
			now := time.Now()
			x := systemSample{now: now, tlsExpiry: now.Add(time.Hour)}
			x.snapshot.JobsStale = true
			must(a.publishSystem(ctx, x, roles))
			must(a.publishSystem(ctx, x, roles))
			check := func(owner string, want int, category string) {
				t.Helper()
				ac, err := a.noticeAccess(ctx, owner, false)
				must(err)
				p, err := s.visibleInbox(ctx, owner, "", "", "", 0, false, ac)
				must(err)
				if p.Unread != want || len(p.Items) != want || want > 0 && p.Items[0].Category != category {
					t.Fatal(owner, p)
				}
			}
			if s.postgres {
				check("alice", 1, "manager")
				check("bob", 1, "manager")
				check("carol", 1, "manager")
				exec(`DELETE FROM ageui_custom_members WHERE cluster_id=$1`)
				check("carol", 0, "")
				exec("DELETE FROM ageui_user_roles WHERE cluster_id=$1")
				check("bob", 0, "")
				exec(`INSERT INTO ageui_role_permissions VALUES ($1,'operator','notifications.data',false)`)
			} else {
				check("alice", 1, "admin")
				check("bob", 0, "")
				a.roles.Store(nil)
			}
			var body string
			must(s.db.QueryRow("SELECT body FROM ageui_notification_queue WHERE cluster_id=$1", s.cluster).Scan(&body))
			if !strings.Contains(body, "Задачи") {
				t.Fatal(body)
			}
			// A revoked grant must discard the queued message before SMTP, even
			// when the API permission snapshot has not refreshed yet.
			processed, err := a.deliverNotification(ctx, now)
			must(err)
			if !processed {
				t.Fatal("expected queued service mail")
			}
			var count int
			must(s.db.QueryRow("SELECT COUNT(*) FROM ageui_notification_queue WHERE cluster_id=$1", s.cluster).Scan(&count))
			if count != 0 {
				t.Fatal("stale service mail", count)
			}
		})
	}
}
