package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestActiveSessions(t *testing.T) {
	app := &application{origin: localOrigin, sessionTTL: time.Hour}
	checkActiveSessions(t, app, app)
}

func checkActiveSessions(t *testing.T, first, second *application) {
	t.Helper()
	signIn := func(a *application, user string) *http.Cookie {
		r := httptest.NewRequest("POST", "/api/login", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/130 Safari/537.36 sensitive-marker")
		r.Header.Set("X-Forwarded-For", "192.0.2.99")
		w := httptest.NewRecorder()
		if a.issueSession(w, r, "", user, "", oidcBinding{}, nil, false, nil) != "success" {
			t.Fatal("issue session")
		}
		return w.Result().Cookies()[0]
	}
	current := signIn(first, "owner")
	other := signIn(second, "owner")
	foreign := signIn(first, "someone")
	id := func(c *http.Cookie) string {
		digest := sha256.Sum256([]byte(c.Value))
		return publicSessionID(digest[:])
	}
	call := func(cookie *http.Cookie, origin, source, target string, want int) []activeSession {
		t.Helper()
		method := "GET"
		if target != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/profile/sessions", strings.NewReader(url.Values{"current": {source}, "target": {target}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		second.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
		if want != 200 {
			return nil
		}
		for _, secret := range []string{current.Value, other.Value, id(foreign), "sensitive-marker", "192.0.2.99"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("unexpected session disclosure")
			}
		}
		var items []activeSession
		if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		return items
	}
	call(nil, "", "", "", 401)
	if err := first.rotateSession(t.Context(), "", "expired", session{username: "owner", expiresAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	list := call(current, "", "", "", 200)
	if len(list) != 2 || !list[0].Current || list[0].ID != id(current) || list[1].Current || list[1].ID != id(other) || list[0].Device != "Chrome · Windows" || list[0].Method != "ldap" || list[0].IP != "192.0.2.1" || list[0].Last.IsZero() || list[0].Started.IsZero() {
		t.Fatal(list)
	}
	call(current, "https://other.invalid", id(current), "others", 403)
	call(current, first.origin, id(current), id(current), 400)
	call(other, first.origin, id(current), "others", 400)
	call(current, first.origin, id(current), id(foreign), 204)
	call(current, first.origin, id(current), id(other), 204)
	call(other, "", "", "", 401)
	signIn(first, "owner")
	call(current, first.origin, id(current), "others", 204)
	if len(call(current, "", "", "", 200)) != 1 {
		t.Fatal("bulk logout")
	}
	if _, ok, err := first.lookupSession(t.Context(), foreign.Value); !ok || err != nil {
		t.Fatal("foreign session lost")
	}
}

func checkAdminSessions(t *testing.T, first, second *application) {
	t.Helper()
	ctx := t.Context()
	const admin = "ldap.matrix-admin"
	const name = "session-user"
	start := func(token, user string) {
		t.Helper()
		if err := first.rotateSession(ctx, "", token, session{username: user, expiresAt: time.Now().Add(time.Hour), info: &sessionInfo{method: "ldap", started: time.Now()}}); err != nil {
			t.Fatal(err)
		}
	}
	start(admin, "alice")
	start("ldap.first", name)
	start("ldap.second", name)
	if h := first.ha; h != nil {
		// A session for the same login in another cluster must neither appear
		// in the card nor be revoked by the local "end all" action.
		digest := sha256.Sum256([]byte("ldap.remote"))
		if _, err := h.db.ExecContext(ctx, "INSERT INTO ageui_ha_session(cluster,digest,username,expires) VALUES($1,$2,$3,now()+interval '1 hour')", h.cluster+"-other", digest[:], name); err != nil {
			t.Fatal(err)
		}
	}
	start("ldap.other", "alice")
	id := func(token string) string { digest := sha256.Sum256([]byte(token)); return publicSessionID(digest[:]) }
	call := func(token, origin, user, current, target string, want int) []activeSession {
		t.Helper()
		method := "GET"
		path := "/api/admin/sessions"
		params := url.Values{"name": {user}}
		if target == "" {
			path += "?" + params.Encode()
		} else {
			method = "POST"
			params.Set("current", current)
			params.Set("target", target)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(params.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		second.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("admin sessions: got %d want %d", w.Code, want)
		}
		if want != 200 {
			return nil
		}
		var result struct {
			Current  string
			Sessions []activeSession
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Current != id(token) || strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), "ldap.first") {
			t.Fatal("invalid session data", err)
		}
		return result.Sessions
	}
	origin := second.origin
	call("ldap.first", origin, "alice", "", "", 403)
	call("ldap.first", origin, "alice", id("ldap.first"), "others", 403)
	call(admin, origin, "", "", "", 400)
	if users, err := second.listAdminUsers(ctx, name); err != nil || len(users) != 1 || users[0].Name != name {
		t.Fatal("missing session owner", err)
	}
	if got := call(admin, origin, name, "", "", 200); len(got) != 2 || got[0].Current || got[1].Current {
		t.Fatal(got)
	}
	call(admin, "https://other.invalid", name, id(admin), "others", 403)
	call(admin, origin, name, id("ldap.other"), "others", 400)
	call(admin, origin, "alice", id(admin), id(admin), 400)
	call(admin, origin, name, id(admin), id("ldap.other"), 204)
	call(admin, origin, name, id(admin), id("ldap.first"), 204)
	if got := call(admin, origin, name, "", "", 200); len(got) != 1 || got[0].ID != id("ldap.second") {
		t.Fatal(got)
	}
	call(admin, origin, name, id(admin), "others", 204)
	if got := call(admin, origin, name, "", "", 200); len(got) != 0 {
		t.Fatal(got)
	}
	if got := call(admin, origin, "alice", "", "", 200); len(got) < 2 || !got[0].Current {
		t.Fatal(got)
	}
	call(admin, origin, "alice", id(admin), "others", 204)
	if got := call(admin, origin, "alice", "", "", 200); len(got) != 1 || !got[0].Current {
		t.Fatal(got)
	}
	for _, token := range []string{"ldap.first", "ldap.second", "ldap.other"} {
		if _, ok, err := first.lookupSession(ctx, token); err != nil || ok {
			t.Fatal("session survived revocation", err)
		}
	}
	var count int
	if err := second.shares.db.QueryRowContext(ctx, `SELECT count(*) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND target=$2 AND result='success' AND action IN ('sessions.end','sessions.all')`, second.shares.cluster, name).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
	if h := first.ha; h != nil {
		remote := application{ha: &haCluster{db: h.db, cluster: h.cluster + "-other"}}
		list, err := remote.listSessions(ctx, name, "")
		if err != nil || len(list) != 1 || list[0].ID != id("ldap.remote") {
			t.Fatal("cross-cluster revocation", err)
		}
	}
	checkAccountBlocks(t, first, second, admin)
}

func checkAccountBlocks(t *testing.T, first, second *application, admin string) {
	t.Helper()
	ctx := t.Context()
	s := second.shares
	const name = "block-target"
	if _, err := s.inboxPreferences(ctx, name); err != nil {
		t.Fatal(err)
	}
	start := func(token string) error {
		return first.rotateSession(ctx, "", token, session{username: name, expiresAt: time.Now().Add(time.Hour)})
	}
	for _, token := range []string{"ldap.block", "oidc.block"} {
		if err := start(token); err != nil {
			t.Fatal(err)
		}
	}
	call := func(token, origin, body string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", blockPath, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		second.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("block got %d want %d %s", w.Code, want, w.Body)
		}
	}
	const block = `{"name":"block-target","action":"block","revision":"0","reason":"access review"}`
	origin := second.origin
	call(admin, "https://other.invalid", block, 403)
	call("ldap.block", origin, block, 403)
	call(admin, origin, strings.Replace(block, name, "alice", 1), 403)
	call(admin, origin, strings.Replace(block, "access review", " ", 1), 400)
	call(admin, origin, strings.Replace(block, "{", `{"until":"2000-01-01T00:00:00Z",`, 1), 400)
	call(admin, origin, block, 204)
	call(admin, origin, block, 409)
	if err := start("ldap.retry"); err != errBlocked {
		t.Fatal("login during block", err)
	}
	if first.ha == nil {
		old := first.authenticate
		first.authenticate = func(string, string, memberships) (bool, string, error) { return true, "", nil }
		defer func() { first.authenticate = old }()
		r := httptest.NewRequest("POST", "/api/login", strings.NewReader("username=block-target&password=test"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		first.ServeHTTP(w, r)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "account_blocked") || len(w.Result().Cookies()) != 0 {
			t.Fatal("LDAP block", w.Code, w.Body)
		}
	}
	users, err := second.listAdminUsers(ctx, name)
	if err != nil || len(users) != 1 || !users[0].Blocked || users[0].BlockRevision != "1" || users[0].BlockedUntil != nil {
		t.Fatal(users, err)
	}
	call(admin, origin, `{"name":"block-target","action":"unblock","revision":"1","reason":"verified"}`, 204)
	for _, token := range []string{"ldap.block", "oidc.block"} {
		if _, ok, err := first.lookupSession(ctx, token); ok || err != nil {
			t.Fatal("revoked session restored", err)
		}
	}
	if err := start("ldap.released"); err != nil {
		t.Fatal(err)
	}
	until := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	timed := strings.Replace(strings.Replace(block, `"0"`, `"2"`, 1), "{", `{"until":"`+until+`",`, 1)
	call(admin, origin, timed, 204)
	if _, err := s.db.ExecContext(ctx, `UPDATE ageui_account_blocks SET until_at=now()-interval '1 minute' WHERE cluster_id=$1 AND username=$2`, s.cluster, name); err != nil {
		t.Fatal(err)
	}
	if err := start("ldap.expired"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := first.lookupSession(ctx, "ldap.released"); ok || err != nil {
		t.Fatal("expired block restored session", err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM ageui_audit WHERE cluster_id=$1 AND username='alice' AND target=$2 AND result='success' AND ((action='users.block' AND reason='access review' AND subsequent IN ('permanent',$3)) OR (action='users.unblock' AND reason='verified' AND prior='permanent'))`, s.cluster, name, until).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
}
