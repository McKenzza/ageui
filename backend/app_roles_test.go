package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAppRolesSQLite(t *testing.T) {
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/test.sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	a := application{shares: s, adminUsers: map[string]bool{"alice": true}}
	if got, err := a.appRoles(t.Context(), "alice"); err != nil || !slices.Equal(got, []string{"administrator"}) {
		t.Fatal(got, err)
	}
}

func TestAppRolesPostgres(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	cluster := fmt.Sprintf("roles-%d", time.Now().UnixNano())
	open := func(id string) *application {
		s, err := openJobShares(metricsConfig{driver: "postgres", postgresDSN: dsn, clusterID: id})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.db.Close() })
		return &application{shares: s}
	}
	a, b := open(cluster), open(cluster)
	done := make(chan error, 2)
	for _, app := range []*application{a, b} {
		go func() { done <- app.shares.initAppRoles(ctx) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	db := a.shares.db
	defer db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1", cluster)
	grant := func(role string) error {
		_, err := db.ExecContext(ctx, `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by)
			VALUES ($1,'alice',$2,'test')`, cluster, role)
		return err
	}
	var catalog string
	if err := db.QueryRowContext(ctx, "SELECT string_agg(name, ',' ORDER BY name) FROM ageui_roles").Scan(&catalog); err != nil || catalog != "administrator,user" {
		t.Fatal(catalog, err)
	}
	for _, role := range []string{"administrator", "user"} {
		if err := grant(role); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"manager", "operator", "viewer", "analyst", "auditor", "invalid", "administrator"} {
		if grant(role) == nil {
			t.Fatal("unexpected grant", role)
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO ageui_user_roles(cluster_id,username,role,granted_by,granted_at,expires_at)
		VALUES ($1,'expired','administrator','test',now()-interval '2 days',now()-interval '1 day')`, cluster)
	if err != nil {
		t.Fatal(err)
	}
	check := func(app *application, user string, want ...string) {
		t.Helper()
		got, err := app.appRoles(ctx, user)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: got %v want %v: %v", user, got, want, err)
		}
	}
	a.adminUsers = map[string]bool{"alice": true}
	check(a, "alice", "administrator", "user")
	check(b, "Alice")
	check(b, "expired")
	check(open(cluster+"-other"), "alice")
	if err := b.shares.initAppRoles(ctx); err != nil {
		t.Fatal(err)
	}
	profile := func(app *application) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		app.serveProfile(w, httptest.NewRequest("GET", "/api/profile", nil), "alice", "ldap.test")
		return w
	}
	checkAdmin := func(want bool) {
		t.Helper()
		if got, err := b.permitted(ctx, "alice", adminOpen); err != nil || got != want {
			t.Fatalf("admin permission: got %v, %v; want %v", got, err, want)
		}
	}
	checkAdmin(true)
	w := profile(b)
	var p struct {
		AgeUIAdmin bool
		AgeUIRoles []string
		Role       string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 200 || !p.AgeUIAdmin || p.Role != "unknown" || !slices.Equal(p.AgeUIRoles, []string{"administrator", "user"}) {
		t.Fatalf("profile: %s", w.Body.String())
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM ageui_user_roles WHERE cluster_id=$1 AND username='alice' AND role='administrator'", cluster); err != nil {
		t.Fatal(err)
	}
	checkAdmin(false)
	check(b, "alice", "user")
	check(a, "alice", "administrator", "user")
	t.Run("admin users", func(t *testing.T) {
		a.origin = localOrigin
		a.auditDays = 90
		if err := a.shares.initAudit(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := a.shares.inboxPreferences(ctx, "bob"); err != nil {
			t.Fatal(err)
		}
		call := func(owner, path, body string, want int) string {
			t.Helper()
			method := "GET"
			if body != "" {
				method = "POST"
			}
			url := "/api/admin/users" + path
			if strings.HasPrefix(path, "/permissions") || strings.HasPrefix(path, "/roles") || path == "/role-mappings" {
				url = "/api/admin" + path
			}
			r := httptest.NewRequest(method, url, strings.NewReader(body))
			r.Header.Set("Origin", localOrigin)
			r.Header.Set("Content-Type", "application/json")
			token := "ldap.test-" + owner
			a.sessions.start(token, owner, time.Now().Add(time.Hour))
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s: %d %s", owner, w.Code, w.Body)
			}
			return w.Body.String()
		}
		t.Run("user activity", func(t *testing.T) {
			oldJobs, oldScope := a.jobs, a.allowClusterJobs
			defer func() { a.jobs, a.allowClusterJobs = oldJobs, oldScope }()
			a.allowClusterJobs = false
			const period = "&from=2026-01-01&until=2026-02-01"
			call("alice", "/usage?name=alice"+period+"&until=bad", "", 400)
			call("alice", "/usage?name=bob"+period, "", 403)
			call("bob", "/usage?name=bob"+period, "", 403)
			call("alice", "/usage?name=alice"+period, "", 404)
			call("alice", "/quotas?name=*", "", 400)
			call("alice", "/quotas?name=bob&name=alice", "", 400)
			call("bob", "/quotas?name=bob", "", 403)
			call("alice", "/quotas?name=bob", "", 403)
			call("alice", "/quotas?name=alice", "", 503)
			call("alice", "/activity", "", 400)
			call("alice", "/activity?name=bob&name=alice", "", 400)
			call("alice", "/activity?name=bob", "", 403)
			call("alice", "/activity?name=alice", "", 503)
			queue, n1, n2 := "compute.q", "n1.example.org", "n1.example.net"
			stamp := time.Now().UTC()
			a.jobs = &jobCache{updatedAt: stamp, stale: true, byOwner: map[string][]job{
				"alice": {{Status: "running", Slots: 99}},
				"bob": {
					{Status: "running", Queue: &queue, Node: &n2, Slots: 4, Name: "private-name"},
					{Status: "suspended", Queue: &queue, Node: &n1, Slots: 2},
					{Status: "running", Queue: &queue, Node: &n2, Slots: 1},
					{Status: "pending", Tasks: "1-50", Slots: 200},
					{Status: "held", Slots: 10}, {Status: "error"}, {Status: "unknown"},
				},
			}}
			if !strings.Contains(call("alice", "/activity?name=alice", "", 200), `"slots":99`) {
				t.Fatal("own activity")
			}
			a.allowClusterJobs = true
			fixtureRoot, err := filepath.Abs("../tests/testdata/grid-engine")
			if err != nil {
				t.Fatal(err)
			}
			engine, err := newGridEngine(ctx, fixtureRoot, "default", 1)
			if err != nil {
				t.Fatal(err)
			}
			oldEngine := a.jobEngine
			defer func() { a.jobEngine = oldEngine }()
			a.jobEngine = engine
			if !strings.Contains(call("alice", "/quotas?name=alice", "", 200), `"used":"1"`) {
				t.Fatal("missing quota")
			}
			if !strings.Contains(call("alice", "/quotas?name=bob", "", 200), `"rules":[]`) {
				t.Fatal("expected empty quotas")
			}
			call("bob", "/activity?name=bob", "", 403)
			read := func(name string) userActivity {
				t.Helper()
				raw := call("alice", "/activity?name="+name, "", 200)
				var got userActivity
				if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Name != name || strings.Contains(raw, "private-name") {
					t.Fatal(raw, err)
				}
				return got
			}
			got := read("bob")
			if !got.Stale || !got.UpdatedAt.Equal(stamp) || got.Slots != 7 || !slices.Equal(got.Nodes, []string{n2, n1}) || !slices.Equal(got.Queues, []string{queue}) ||
				!maps.Equal(got.Counts, map[string]int{"running": 2, "pending": 1, "suspended": 1, "held": 1, "error": 1, "unknown": 1}) {
				t.Fatal(got)
			}
			if empty := read("Bob"); len(empty.Counts) != 0 || empty.Slots != 0 || len(empty.Nodes) != 0 || len(empty.Queues) != 0 {
				t.Fatal(empty)
			}
		})
		t.Run("registry filters", func(t *testing.T) {
			old := a.roles.Load()
			defer a.roles.Store(old)
			a.roles.Store(&gridRoles{managers: map[string]bool{"filter-both": true}, operators: map[string]bool{"filter-both": true, "filter-op": true}})
			defer db.ExecContext(ctx, "DELETE FROM ageui_account_blocks WHERE cluster_id=$1 AND username LIKE 'filter-%'", cluster)
			if _, err := db.ExecContext(ctx, `INSERT INTO ageui_account_blocks(cluster_id,username,generation,blocked,until_at)
				SELECT $1,'filter-' || i,1,true,now()-interval '1 day' FROM generate_series(1,105) i
				UNION ALL SELECT $1,'filter-z',1,true,NULL`, cluster); err != nil {
				t.Fatal(err)
			}
			check := func(filters string, want ...string) {
				t.Helper()
				var page struct {
					Users []adminUser
					More  bool
				}
				if err := json.Unmarshal([]byte(call("alice", "?q=filter-&"+filters, "", 200)), &page); err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, u := range page.Users {
					got = append(got, u.Name)
				}
				if page.More || !slices.Equal(got, want) {
					t.Fatal(filters, got, page.More)
				}
			}
			check("state=blocked&gridRole=user", "filter-z")
			check("state=unblocked&gridRole=manager", "filter-both")
			check("gridRole=operator", "filter-both", "filter-op")
			check("state=blocked&gridRole=operator")
			call("alice", "?state=bad", "", 400)
			call("alice", "?gridRole=bad", "", 400)
			call("alice", "?permissions=bob&state=blocked", "", 400)
			call("bob", "?state=blocked", "", 403)
		})
		t.Run("successful sign-ins", func(t *testing.T) {
			defer db.ExecContext(ctx, "DELETE FROM ageui_login_history WHERE cluster_id=$1", cluster)
			for i := range 11 {
				method := "ldap"
				if i == 0 || i == 10 {
					method = "oidc"
				}
				sess := session{username: "history-user", expiresAt: time.Now().Add(time.Hour), info: &sessionInfo{method: method, ip: "192.0.2.123", device: "private-device"}}
				if err := b.rotateSession(ctx, "", "local-test", sess); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.rotateSession(ctx, "local-test", "", session{}); err != nil {
				t.Fatal(err)
			}
			call("bob", "?q=history-user", "", 403)
			raw := call("alice", "?q=history-user", "", 200)
			var page struct{ Users []adminUser }
			if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Users) != 1 || strings.Contains(raw, "private-device") || strings.Contains(raw, "192.0.2.123") {
				t.Fatal(raw, err)
			}
			events := page.Users[0].SignIns
			if len(events) != 10 || events[0].Method != "oidc" || events[0].At.IsZero() {
				t.Fatal(events)
			}
			for i := 1; i < len(events); i++ {
				if events[i].Method != "ldap" || events[i].At.After(events[i-1].At) {
					t.Fatal(events)
				}
			}
			other := open(cluster + "-other")
			if err := other.shares.ensureInbox(ctx); err != nil {
				t.Fatal(err)
			}
			if users, err := other.listAdminUsers(ctx, "history-user"); err != nil || len(users) != 0 {
				t.Fatal(users, err)
			}
		})
		t.Run("role mappings", func(t *testing.T) {
			const path = "/role-mappings"
			const body = `{"source":"ldap.memberOf","name":"cn=ops","roles":["administrator","user"],"enabled":true}`
			call("bob", path, body, 403)
			call("alice", path, strings.Replace(body, "administrator", "manager", 1), 400)
			call("alice", path, body, 204)
			call("alice", path, body, 409)
			var rows []roleMapping
			if err := json.Unmarshal([]byte(call("alice", path, "", 200)), &rows); err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			w := httptest.NewRecorder()
			a.sessionTTL = time.Hour
			if a.issueSession(w, httptest.NewRequest("POST", "/api/login", nil), "", "bob", "", oidcBinding{}, nil, false, memberships{"ldap.memberOf": {"cn=ops"}}) != "success" {
				t.Fatal(w.Body)
			}
			profile := func(want bool) {
				r := httptest.NewRequest("GET", "/api/profile", nil)
				r.AddCookie(w.Result().Cookies()[0])
				out := httptest.NewRecorder()
				a.ServeHTTP(out, r)
				var summary permissionSummary
				if json.Unmarshal(out.Body.Bytes(), &summary) != nil || summary.AgeUIAdmin != want || summary.Permissions[adminRolesManage] || summary.Permissions[adminOpen] != want || out.Code != 200 {
					t.Fatal(out.Code, out.Body)
				}
			}
			profile(true)
			if !strings.Contains(call("alice", "?q=bob", "", 200), "cn=ops") {
				t.Fatal("missing source")
			}
			rows[0].Enabled = false
			change, err := json.Marshal(rows[0])
			if err != nil {
				t.Fatal(err)
			}
			call("alice", path, string(change), 204)
			profile(false)
			call("alice", path, string(change), 409)
			if err := json.Unmarshal([]byte(call("alice", path, "", 200)), &rows); err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			remove, err := json.Marshal(struct {
				roleMapping
				Delete bool `json:"delete"`
			}{rows[0], true})
			if err != nil {
				t.Fatal(err)
			}
			call("alice", path, string(remove), 204)
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT action) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND result='success' AND action LIKE 'mapping.%'`, cluster).Scan(&count); err != nil || count != 3 {
				t.Fatal(count, err)
			}
		})
		request := func(owner, body string, want int) string { t.Helper(); return call(owner, "", body, want) }
		inspect := func(target string) userPermissions {
			t.Helper()
			var info userPermissions
			if err := json.Unmarshal([]byte(call("alice", "?permissions="+target, "", 200)), &info); err != nil {
				t.Fatal(err)
			}
			summary, err := a.permissionSummary(ctx, target)
			if err != nil || !maps.Equal(info.Permissions, summary.Permissions) || len(info.Reasons) != len(builtinPermissions) {
				t.Fatal(info, err)
			}
			return info
		}
		call("bob", "?permissions=alice", "", 403)
		call("alice", "?permissions=bo", "", 404)
		call("alice", "?permissions=", "", 400)
		if root := inspect("alice"); !root.Permissions[adminUsersManage] || len(root.Changes) != 0 {
			t.Fatal(root)
		}
		before := inspect("bob")
		if !before.Changes[adminAuditRead] || before.Changes[adminUsersManage] {
			t.Fatal(before)
		}
		check(b, "bob")
		const give = `{"name":"bob","action":"grant"}`
		request("bob", give, 403)
		request("alice", `{"name":"alice","action":"revoke"}`, 403)
		request("alice", `{"name":"unknown","action":"grant"}`, 409)
		request("alice", give, 204)
		check(b, "bob", "administrator")
		request("bob", "", 403)
		call("bob", "?permissions=alice", "", 403)
		after := inspect("bob")
		for p, original := range before.Permissions {
			value, changed := before.Changes[p]
			reverse, undo := after.Changes[p]
			if changed != (original != after.Permissions[p]) || changed != undo || changed && (value != after.Permissions[p] || reverse != original) {
				t.Fatal(p, before, after)
			}
		}
		request("alice", give, 409)
		var page struct{ Users []adminUser }
		if err := json.Unmarshal([]byte(request("alice", "", 200)), &page); err != nil {
			t.Fatal(err)
		}
		var rev string
		for _, u := range page.Users {
			if u.Name == "bob" && u.Active && u.GrantedBy == "alice" {
				rev = u.Revision
			}
		}
		if rev == "" {
			t.Fatal(page)
		}
		request("alice", fmt.Sprintf(`{"name":"bob","action":"extend","revision":%q,"term":"1h"}`, rev), 409)
		request("alice", `{"name":"bob","action":"revoke","revision":"old"}`, 409)
		request("alice", fmt.Sprintf(`{"name":"bob","action":"revoke","revision":%q}`, rev), 204)
		check(b, "bob")
		t.Run("temporary", func(t *testing.T) {
			read := func() adminUser {
				t.Helper()
				users, err := a.listAdminUsers(ctx, "bob")
				if err != nil || len(users) != 1 {
					t.Fatal(users, err)
				}
				return users[0]
			}
			for _, term := range []string{"null", `""`, `"5d"`, `"2020-01-01T00:00:00Z"`} {
				request("alice", `{"name":"bob","action":"grant","term":`+term+"}", 400)
			}
			request("alice", `{"name":"bob","action":"grant","term":"1h"}`, 204)
			first := read()
			if !first.Active || first.Expires == nil || first.Expires.Sub(*first.GrantedAt) != time.Hour {
				t.Fatal(first)
			}
			check(b, "bob", "administrator")
			extend := func(u adminUser, term string, want int) {
				request("alice", fmt.Sprintf(`{"name":"bob","action":"extend","revision":%q,"term":%q}`, u.Revision, term), want)
			}
			extend(first, first.Expires.Add(-time.Minute).Format(time.RFC3339), 409)
			extend(first, "7d", 204)
			extend(first, "1d", 409)
			next := read()
			if next.Expires.Sub(*first.Expires) != 168*time.Hour || !next.GrantedAt.Equal(*first.GrantedAt) {
				t.Fatal(next)
			}
			end := next.Expires.Add(24 * time.Hour).Truncate(time.Second)
			extend(next, end.Format(time.RFC3339), 204)
			if !read().Expires.Equal(end) {
				t.Fatal("custom expiration")
			}
			if _, err := db.ExecContext(ctx, `UPDATE ageui_user_roles SET granted_at=now()-interval '2 hours',expires_at=now()-interval '1 hour' WHERE cluster_id=$1 AND username='bob'`, cluster); err != nil {
				t.Fatal(err)
			}
			check(b, "bob")
			expired := read()
			extend(expired, "30d", 409)
			request("alice", fmt.Sprintf(`{"name":"bob","action":"grant","revision":%q,"term":%q}`, expired.Revision, end.Format(time.RFC3339)), 204)
			current := read()
			if !current.Expires.Equal(end) {
				t.Fatal(current)
			}
			request("alice", fmt.Sprintf(`{"name":"bob","action":"revoke","revision":%q}`, current.Revision), 204)
			check(b, "bob")
		})
		t.Run("permission matrix", func(t *testing.T) {
			const path = "/permissions"
			const deny = `{"role":"user","permission":"nodes.read","previous":"default","value":"deny"}`
			call("bob", path, "", 403)
			call("bob", path, deny, 403)
			call("alice", path, strings.Replace(deny, "nodes.read", "admin.roles.manage", 1), 400)
			call("alice", path, strings.Replace(deny, "user", "root", 1), 400)
			call("alice", path, deny, 204)
			call("alice", path, deny, 409)
			var rows map[permission]map[string]string
			if err := json.Unmarshal([]byte(call("alice", path, "", 200)), &rows); err != nil || len(rows) != 18 || rows[nodesRead]["user"] != "deny" || rows[nodesRead]["manager"] != "default" {
				t.Fatal(rows, err)
			}
			call("alice", path, `{"role":"user","permission":"nodes.read","previous":"deny","value":"allow"}`, 204)
			call("alice", path, `{"role":"user","permission":"nodes.read","previous":"allow","value":"default"}`, 204)
			rules, err := a.shares.readPermissions(ctx)
			if err != nil || rules[nodesRead].allow != 0 || rules[nodesRead].deny != 0 || len(rules[nodesRead].custom) != 0 {
				t.Fatal(rules, err)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND target='user.nodes.read' AND result='success'`, cluster).Scan(&count); err != nil || count != 3 {
				t.Fatal(count, err)
			}
		})
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT action) FROM ageui_audit
 WHERE cluster_id=$1 AND username='alice' AND target='bob' AND result='success' AND action IN ('users.grant','users.revoke','users.extend')`, cluster).Scan(&count); err != nil || count != 3 {
			t.Fatal(count, err)
		}
		if _, err := a.shares.inboxPreferences(ctx, "expired"); err != nil {
			t.Fatal(err)
		}
		var revision string
		if err := db.QueryRowContext(ctx, "SELECT xmin::text FROM ageui_user_roles WHERE cluster_id=$1 AND username='expired'", cluster).Scan(&revision); err != nil {
			t.Fatal(err)
		}
		request("alice", fmt.Sprintf(`{"name":"expired","action":"grant","revision":%q}`, revision), 204)
		check(b, "expired", "administrator")
		t.Run("custom roles", func(t *testing.T) {
			const path = "/roles"
			const previewPath = "/roles?name=bob&role=reviewer"
			const create = `{"action":"create","role":"reviewer"}`
			call("bob", path, create, 403)
			call("bob", previewPath, "", 403)
			for _, role := range []string{"administrator", "manager", "operator", "user", "bad role", "unknown"} {
				call("alice", path, strings.Replace(create, "reviewer", role, 1), 400)
			}
			call("alice", path, create, 204)
			call("alice", path, create, 409)
			call("alice", "/roles?name=missing&role=reviewer", "", 409)
			preview := func(action string) (string, map[permission]bool) {
				t.Helper()
				var info rolePreview
				if err := json.Unmarshal([]byte(call("alice", previewPath, "", 200)), &info); err != nil || info.Action != action || info.Revision == "" {
					t.Fatal(info, err)
				}
				raw, err := json.Marshal(info.roleChange)
				if err != nil {
					t.Fatal(err)
				}
				return string(raw), info.Changes
			}
			stale, changes := preview("assign")
			if len(changes) != 0 {
				t.Fatal(changes)
			}
			const deny = `{"role":"reviewer","permission":"history.read.own","previous":"default","value":"deny"}`
			call("alice", "/permissions", strings.Replace(deny, "history.read.own", "admin.open", 1), 400)
			call("alice", "/permissions", deny, 204)
			call("alice", "/permissions", deny, 409)
			call("alice", path, stale, 409)
			body, changes := preview("assign")
			if v, ok := changes[searchRead]; !ok || v || changes[historyReadOwn] {
				t.Fatal(changes)
			}
			call("alice", path, body, 204)
			call("alice", path, body, 409)
			if err := b.shares.initAppRoles(ctx); err != nil {
				t.Fatal(err)
			}
			var impact ruleImpact
			if err := json.Unmarshal([]byte(call("alice", "/permissions?role=reviewer&permission=history.read.own&value=default", "", 200)), &impact); err != nil || impact.Members != 1 || impact.Affected != 1 || impact.Gains[searchRead] != 1 || impact.Gains[historyReadOwn] != 1 || len(impact.Losses) != 0 {
				t.Fatal(impact, err)
			}
			check(b, "bob", "reviewer")
			var result struct{ Users []adminUser }
			if err := json.Unmarshal([]byte(call("alice", "?q=bob", "", 200)), &result); err != nil || len(result.Users) != 1 || len(result.Users[0].CustomGrants) != 1 {
				t.Fatal(result, err)
			}
			if grant := result.Users[0].CustomGrants[0]; grant.Role != "reviewer" || grant.GrantedBy != "alice" || grant.GrantedAt.IsZero() {
				t.Fatal(grant)
			}
			check(open(cluster+"-other"), "bob")
			for _, api := range []*application{a, b} {
				api.permissions = &permissionCache{store: api.shares}
				if err := api.permissions.refresh(ctx); err != nil {
					t.Fatal(err)
				}
			}
			defer func() { a.permissions = nil; b.permissions = nil }()
			if info := inspect("bob"); info.Permissions[historyReadOwn] || info.Permissions[searchRead] || info.Reasons[historyReadOwn] != "denied" {
				t.Fatal(info)
			}
			if ok, err := b.permitted(ctx, "bob", searchRead); err != nil || ok {
				t.Fatal(ok, err)
			}
			if ok, err := b.permitted(ctx, "alice", searchRead); err != nil || !ok {
				t.Fatal(ok, err)
			}
			before, err := b.permissionSummary(ctx, "bob")
			if err != nil || before.AgeUIAdmin || before.Permissions[adminOpen] {
				t.Fatal(before, err)
			}
			body, changes = preview("remove")
			if !changes[searchRead] || !changes[historyReadOwn] {
				t.Fatal(changes)
			}
			call("alice", path, body, 204)
			check(b, "bob")
			after, err := b.permissionSummary(ctx, "bob")
			if err != nil || !after.Permissions[searchRead] || after.PermissionsRevision == before.PermissionsRevision {
				t.Fatal(after, err)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT action) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND result='success' AND action IN ('roles.create','roles.assign','roles.remove')`, cluster).Scan(&count); err != nil || count != 3 {
				t.Fatal(count, err)
			}
		})
		t.Run("admin sessions", func(t *testing.T) {
			b.sessions.start("idle", "block-target", time.Now().Add(time.Hour))
			checkAdminSessions(t, a, a)
			if _, ok, err := b.lookupSession(ctx, "idle"); err != nil || ok {
				t.Fatal("idle peer accepted revoked session", err)
			}
		})
	})
	b.adminUsers = a.adminUsers
	b.shares.db.Close()
	w = httptest.NewRecorder()
	if b.requirePermission(w, httptest.NewRequest("GET", "/", nil), "alice", adminOpen) || w.Code != 503 {
		t.Fatalf("admin permission lookup failure: %d", w.Code)
	}
	if ok, err := b.permitted(ctx, "alice", jobsReadOwn); !ok || err != nil {
		t.Fatal("personal permission should not query PostgreSQL", err)
	}
	if w := profile(b); w.Code != 503 {
		t.Fatalf("unavailable roles: %d", w.Code)
	}
}

func TestRoleMappingSources(t *testing.T) {
	claims := map[string]any{"groups": []any{"ops"}, "roles": []any{"ops", 42}, "realm_access": map[string]any{"roles": []any{"viewer"}}, "resource_access": map[string]any{"other": map[string]any{"roles": []any{"ops"}}, "ageui": map[string]any{"roles": []any{"support"}}}}
	groups := oidcMemberships(claims, "ageui")
	rules := []roleMapping{
		{ID: "1", Source: "oidc.groups", Name: "ops", Enabled: true, Roles: []string{"viewer"}},
		{ID: "2", Source: "oidc.roles", Name: "ops", Enabled: true},
		{ID: "3", Source: "oidc.realm", Name: "viewer", Enabled: true},
		{ID: "4", Source: "oidc.client", Name: "ops", Enabled: true},
		{ID: "5", Source: "oidc.client", Name: "support", Enabled: true},
		{ID: "6", Source: "ldap.memberOf", Name: "ops", Enabled: true},
		{ID: "7", Source: "oidc.groups", Name: "OPS", Enabled: true},
		{ID: "8", Source: "oidc.groups", Name: "ops"},
	}
	if got := groups.match(rules); got != "1,3,5" {
		t.Fatal(got)
	}
	if got := combinedRoles([]string{"administrator", "viewer"}, rules[:1]); !slices.Equal(got, []string{"administrator", "viewer"}) {
		t.Fatal(got)
	}
}
