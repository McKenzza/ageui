package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

func TestOIDCConfig(t *testing.T) {
	t.Setenv("AGEUI_AUTH_MODE", "oidc")
	t.Setenv("AGEUI_OIDC_REFRESH", "")
	t.Setenv("AGEUI_ACCESS_URL", "https://ui.example.org")
	t.Setenv("AGEUI_OIDC_ISSUER", "https://id.example.org/realms/grid")
	t.Setenv("AGEUI_OIDC_CLIENT_ID", "ageui")
	t.Setenv("AGEUI_OIDC_CLIENT_SECRET_FILE", "/missing")
	t.Setenv("AGEUI_OIDC_AUTO_REDIRECT", "true")
	parse := func(args ...string) (backendConfig, error) {
		return parseBackendConfig(flag.NewFlagSet("backend", flag.ContinueOnError), args)
	}
	cfg, err := parse()
	if err != nil || !cfg.oidc.auto || !cfg.oidc.refresh || cfg.oidc.logoutMode != "optional" || cfg.oidc.claim != "preferred_username" {
		t.Fatal(err)
	}
	if disabled, err := parse("--oidc-refresh=false"); err != nil || disabled.oidc.refresh {
		t.Fatal("refresh flag", err)
	}
	if _, err := newOIDCLogin(cfg.oidc, cfg.accessURL); err == nil {
		t.Fatal("missing secret")
	}
	for _, arg := range []string{"--oidc-logout-mode=unexpected", "--auth-mode=invalid", "--auth-mode=both", "--oidc-issuer=http://issuer", "--oidc-issuer=https://issuer/?a=b", "--access-url=http://ui", "--oidc-scopes=profile", "--oidc-client-id="} {
		if _, err := parse(arg); err == nil {
			t.Fatal(arg)
		}
	}
	if _, err := parse("--auth-mode=both", "--oidc-auto-redirect=false"); err != nil {
		t.Fatal(err)
	}
}

// Keep the signed-token tests runnable in builders that prohibit loopback sockets.
type oidcTestTransport struct{ handler http.Handler }

func (t oidcTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, req)
	return w.Result(), nil
}

func TestOIDCLogin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://ageui.example.org"
	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"issuer": issuer, "end_session_endpoint": issuer + "/end?tenant=grid", "authorization_endpoint": issuer + "/auth", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys"})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, Use: "sig", Algorithm: "RS256"}}})
	})
	var rotations atomic.Int32
	refreshing := make(chan struct{})
	proceed := make(chan struct{})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		client, secret, _ := r.BasicAuth()
		if r.FormValue("grant_type") == "refresh_token" && client == "ageui" && secret == "test-secret" {
			rotations.Add(1)
			switch r.FormValue("refresh_token") {
			case "rotate":
				writeJSON(w, 200, map[string]any{"access_token": "access", "refresh_token": "rotated", "expires_in": 120})
			case "rotated":
				writeJSON(w, 200, map[string]any{"access_token": "new-access", "expires_in": 120})
			case "offline":
				writeJSON(w, 503, map[string]string{"error": "temporarily_unavailable"})
			case "blocked":
				close(refreshing)
				select {
				case <-proceed:
				case <-time.After(4 * time.Second):
				}
				writeJSON(w, 200, map[string]any{"access_token": "access", "expires_in": 120})
			case "changed", "valid":
				subject := "other"
				if r.FormValue("refresh_token") == "valid" {
					subject = "subject"
				}
				now := time.Now()
				raw, _ := json.Marshal(map[string]any{"iss": issuer, "aud": "ageui", "sub": subject, "roles": []string{"review"}, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
				obj, _ := signer.Sign(raw)
				signed, _ := obj.CompactSerialize()
				writeJSON(w, 200, map[string]any{"access_token": "access", "id_token": signed})
			default:
				writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
			}
			return
		}
		parts := strings.Split(r.FormValue("code"), ".")
		if client != "ageui" || secret != "test-secret" || len(parts) != 3 || parts[1] != oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) || r.FormValue("redirect_uri") != origin+oidcCallback {
			http.Error(w, "invalid exchange", 400)
			return
		}
		now := time.Now()
		claims := map[string]any{"iss": issuer, "aud": "ageui", "sub": "subject", "sid": "browser", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": parts[2], "sge_uid": "alice", "preferred_username": "other"}
		switch parts[0] {
		case "renew", "unverified":
			claims["groups"] = []string{"team"}
			claims["email"] = "alice@example.org"
			claims["email_verified"] = parts[0] == "renew"
		case "hash":
			claims["at_hash"] = "wrong"
		case "wrongnonce":
			claims["nonce"] = "wrong"
		case "issuer":
			claims["iss"] = "https://example.net"
		case "audience":
			claims["aud"] = "other"
		case "expired":
			claims["exp"] = now.Add(-time.Hour).Unix()
		case "missing":
			delete(claims, "sge_uid")
		case "badname":
			claims["sge_uid"] = "bob@example.org"
		case "azp":
			claims["azp"] = "other"
		}
		payload, _ := json.Marshal(claims)
		obj, err := signer.Sign(payload)
		if err != nil {
			t.Error(err)
			return
		}
		token, _ := obj.CompactSerialize()
		if parts[0] == "signature" {
			token = strings.Split(token, ".")[0] + "." + strings.Split(token, ".")[1] + ".AA"
		}
		if parts[0] == "renew" {
			writeJSON(w, 200, map[string]any{"id_token": token, "access_token": "unused", "refresh_token": "rotate", "expires_in": 120})
			return
		}
		writeJSON(w, 200, map[string]string{"id_token": token, "access_token": "unused", "token_type": "Bearer"})
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil && !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	issuer = "https://issuer.example.org"
	dir := t.TempDir()
	cfg := oidcConfig{mode: "oidc", refresh: true, logoutMode: "optional", issuer: issuer, secretFile: dir + "/secret", caFile: dir + "/ca.pem", clientID: "ageui", claim: "sge_uid", emailClaim: "email", scopes: "openid profile", name: "Test"}
	if err = os.WriteFile(cfg.secretFile, []byte("test-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if listener != nil {
		server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux}}
		server.StartTLS()
		defer server.Close()
		issuer = server.URL
		cfg.issuer = issuer
		if err = os.WriteFile(cfg.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		cfg.caFile = ""
	}
	replica := func() *application {
		s, err := newOIDCLogin(cfg, origin)
		if err != nil {
			t.Fatal(err)
		}
		if listener == nil {
			s.client.Transport = oidcTestTransport{mux}
		}
		return &application{origin: origin, secure: true, sso: s, sessionTTL: time.Hour}
	}
	app := replica()
	if err := app.sso.probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	get := func(a *application, path string, cookies ...*http.Cookie) *http.Response {
		req := httptest.NewRequest("GET", origin+path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		return w.Result()
	}
	start := func(a *application, code string) (string, *http.Cookie) {
		res := get(a, "/api/auth/oidc/login")
		loc, err := res.Location()
		if err != nil || !strings.HasPrefix(loc.String(), issuer+"/auth?") || len(res.Cookies()) != 1 {
			t.Fatalf("login: %v %v", loc, err)
		}
		q := loc.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("scope") != "openid profile" || q.Get("state") == "" {
			t.Fatal("authorization request")
		}
		c := res.Cookies()[0]
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Name != flowCookie {
			t.Fatal("flow cookie")
		}
		return oidcCallback + "?state=" + q.Get("state") + "&code=" + code + "." + q.Get("code_challenge") + "." + q.Get("nonce"), c
	}
	post := func(a *application) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", origin+"/api/login", strings.NewReader("username=alice&password=test"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	if post(app).Code != 403 {
		t.Fatal("password enabled")
	}
	for _, tc := range []struct{ code, result string }{{"hash", "invalid_token"}, {"wrongnonce", "invalid_token"}, {"issuer", "invalid_token"}, {"audience", "invalid_token"}, {"expired", "invalid_token"}, {"signature", "invalid_token"}, {"azp", "invalid_token"}, {"missing", "invalid_username"}, {"badname", "invalid_username"}, {"ok", "success"}} {
		path, c := start(app, tc.code)
		if get(app, path).Header.Get("Location") != "/login?sso=invalid_state" {
			t.Fatal("missing cookie")
		}
		if get(app, path+"&state=other", c).Header.Get("Location") != "/login?sso=invalid_state" {
			t.Fatal("duplicate state")
		}
		old := app.cookie("old", 0)
		app.sessions.start("old", "bob", time.Now().Add(time.Hour))
		res := get(app, path, c, old)
		if res.Header.Get("Location") != "/login?sso="+tc.result {
			t.Fatalf("%s: %v", tc.code, res.Header.Get("Location"))
		}
		if tc.result == "success" {
			if len(res.Cookies()) != 2 {
				t.Fatal("session missing")
			}
			session := res.Cookies()[1]
			if owner, ok := app.sessions.owner(session.Value); !ok || owner != "alice" || session.Name != cookieName || session.MaxAge != 0 {
				t.Fatal("invalid owner or cookie")
			}
			profile := get(app, "/api/profile", session)
			var details struct{ AuthMethod, AuthProvider, LogoutMode string }
			if json.NewDecoder(profile.Body).Decode(&details) != nil || details.AuthMethod != "oidc" || details.AuthProvider != "Test" || details.LogoutMode != "optional" {
				t.Fatal(details)
			}
			target, err := url.Parse(app.sso.logoutURL(context.Background()))
			if err != nil || target.Path != "/end" || target.Query().Get("tenant") != "grid" || target.Query().Get("client_id") != "ageui" || target.Query().Get("post_logout_redirect_uri") != origin+"/login?logout=1" || len(target.Query()) != 3 {
				t.Fatal(target, err)
			}
			if _, ok := app.sessions.owner("old"); ok {
				t.Fatal("old session active")
			}
		} else if len(res.Cookies()) != 1 {
			t.Fatal("unexpected session")
		}
		if get(app, path, c).Header.Get("Location") != "/login?sso=invalid_state" {
			t.Fatal("replay")
		}
	}
	path, c := start(app, "ok")
	if get(app, path+"&error=access_denied", c).Header.Get("Location") != "/login?sso=denied" {
		t.Fatal("cancellation")
	}
	limited := replica()
	limited.limits = newAPILimits(defaultAPIConfig(), nil)
	limited.logins.config = defaultLoginConfig()
	limited.logins.config.perIP = 1
	start(limited, "ok")
	if get(limited, "/api/auth/oidc/login").Header.Get("Location") != "/login?sso=rate_limited" {
		t.Fatal("OIDC rate limit")
	}
	path, c = start(app, "ok")
	for digest := range app.sso.pending {
		app.sso.pending[digest] = time.Now().Add(-time.Minute)
	}
	if get(app, path, c).Header.Get("Location") != "/login?sso=invalid_state" {
		t.Fatal("expired state")
	}
	logoutToken := func(overrides map[string]any) string {
		now := time.Now()
		claims := map[string]any{"iss": issuer, "aud": "ageui", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "jti": "logout-1", "sid": "browser", "events": map[string]any{logoutEvent: map[string]any{}}}
		for k, v := range overrides {
			if v == nil {
				delete(claims, k)
			} else {
				claims[k] = v
			}
		}
		data, _ := json.Marshal(claims)
		obj, err := signer.Sign(data)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := obj.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	notify := func(t *testing.T, a *application, raw string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", origin+backchannelPath, strings.NewReader(url.Values{"logout_token": {raw}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want || len(w.Result().Cookies()) != 0 {
			t.Fatalf("backchannel status %d, want %d", w.Code, want)
		}
	}
	t.Run("Email", func(t *testing.T) {
		for code, want := range map[string]string{"renew": "alice@example.org", "unverified": ""} {
			a := replica()
			a.mailer = &mailer{cfg: emailConfig{claim: "email", source: "auto"}}
			path, c := start(a, code)
			cookie := get(a, path, c).Cookies()[1]
			email, address, err := a.sessionEmail(t.Context(), cookie.Value)
			if err != nil || address != want || email.Address != want {
				t.Fatal(code, email, err)
			}
		}
	})
	t.Run("ProfileEmailWithoutSMTP", func(t *testing.T) {
		a := replica()
		path, c := start(a, "renew")
		cookie := get(a, path, c).Cookies()[1]
		response := get(a, "/api/profile", cookie)
		defer response.Body.Close()
		var profile struct {
			ProfileEmail string
			Email        *emailAddress
		}
		if err := json.NewDecoder(response.Body).Decode(&profile); err != nil || profile.ProfileEmail != "alice@example.org" || profile.Email != nil {
			t.Fatal(profile, err)
		}
	})
	t.Run("Refresh", func(t *testing.T) {
		a := replica()
		path, c := start(a, "renew")
		cookie := get(a, path, c).Cookies()[1]
		token := cookie.Value
		load := func() session {
			v, ok := a.sessions.entries.Load(token)
			if !ok {
				t.Fatal("missing session")
			}
			return v.(session)
		}
		original := load()
		if original.refresh == "" || strings.Contains(original.refresh, "rotate") || original.refreshAt.After(time.Now().Add(121*time.Second)) {
			t.Fatal("missing sealed grant")
		}
		if _, err := a.sso.openGrant("different", original); err == nil {
			t.Fatal("grant not bound to cookie")
		}
		before := rotations.Load()
		if _, ok, err := a.lookupSession(t.Context(), token); err != nil || !ok || before != rotations.Load() {
			t.Fatal("early refresh")
		}
		force := func(value string) {
			entry := load()
			g, err := a.sso.openGrant(token, entry)
			if err != nil {
				t.Fatal(err)
			}
			g.Due = time.Now().Add(-time.Second)
			g.Token = value
			g.Retry = time.Time{}
			if err = a.sso.sealGrant(token, &entry, g); err != nil {
				t.Fatal(err)
			}
			a.sessions.entries.Store(token, entry)
		}
		force("rotate")
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() {
				if user, ok, err := a.lookupSession(t.Context(), token); err != nil || !ok || user != "alice" {
					t.Error("refresh failed", err)
				}
			})
		}
		wg.Wait()
		if rotations.Load() != before+1 {
			t.Fatal("concurrent rotation")
		}
		for range 2 {
			entry := load()
			g, err := a.sso.openGrant(token, entry)
			if err != nil || g.Token != "rotated" || entry.due() || entry.expiresAt != original.expiresAt {
				t.Fatal("rotation or deadline", err)
			}
			force("rotated")
			if _, ok, err := a.lookupSession(t.Context(), token); err != nil || !ok {
				t.Fatal("missing replacement", err)
			}
		}
		entry := load()
		entry.mappingIDs = "1"
		a.sessions.entries.Store(token, entry)
		force("valid")
		var matched sessionMappings
		if _, ok, err := a.readMappedSession(t.Context(), token, true, &matched); err != nil || !ok || matched.ids != "" || load().mappingIDs != "" {
			t.Fatal("valid ID token rejected", err)
		}
		force("offline")
		before = rotations.Load()
		for range 2 {
			if _, ok, err := a.lookupSession(t.Context(), token); ok || !errors.Is(err, errRefreshUnavailable) {
				t.Fatal("outage", err)
			}
		}
		if rotations.Load() != before+1 {
			t.Fatal("cooldown")
		}
		if res := get(a, "/api/profile", cookie); res.StatusCode != 503 || res.Header.Get("Retry-After") != "10" {
			t.Fatal("outage response")
		}
		force("blocked")
		wg.Go(func() {
			if _, ok, err := a.lookupSession(t.Context(), token); err != nil || ok {
				t.Error("session restored after logout", err)
			}
		})
		select {
		case <-refreshing:
		case <-time.After(3 * time.Second):
			t.Fatal("refresh did not start")
		}
		notify(t, a, logoutToken(nil), 200)
		close(proceed)
		wg.Wait()
		for _, value := range []string{"changed", "invalid"} {
			a.sessions.entries.Store(token, original)
			force(value)
			if _, ok, err := a.lookupSession(t.Context(), token); err != nil || ok {
				t.Fatal("invalid grant accepted")
			}
			if _, ok := a.sessions.owner(token); ok {
				t.Fatal("rejected session retained")
			}
		}
	})
	t.Run("Backchannel", func(t *testing.T) {
		a := replica()
		path, c := start(a, "ok")
		token := get(a, path, c).Cookies()[1].Value
		a.sessions.start("ldap", "alice", time.Now().Add(time.Hour))
		add := func(key, subject, sid string) {
			a.sessions.entries.Store(key, session{username: "alice", expiresAt: time.Now().Add(time.Hour), binding: a.sso.binding(subject, sid)})
		}
		add("second", "subject", "other")
		add("different", "bob", "third")
		active := func(key string, want bool) {
			t.Helper()
			if _, ok := a.sessions.owner(key); ok != want {
				t.Fatalf("session active=%t, want %t", ok, want)
			}
		}
		for _, bad := range []map[string]any{
			{"nonce": ""}, {"events": nil}, {"events": map[string]any{logoutEvent: true}}, {"iat": time.Now().Add(-time.Hour).Unix()}, {"iat": nil}, {"aud": "wrong"}, {"iss": "wrong"}, {"exp": nil}, {"exp": 1}, {"sid": nil}, {"jti": nil}, {"sub": "subject", "sid": 123},
		} {
			notify(t, a, logoutToken(bad), 400)
		}
		raw := logoutToken(nil)
		notify(t, a, raw[:strings.LastIndex(raw, ".")]+".AA", 400)
		notify(t, a, logoutToken(map[string]any{"sub": "bob", "jti": "mismatch"}), 200)
		active(token, true)
		notify(t, a, raw, 200)
		active(token, false)
		active("second", true)
		add("new", "subject", "browser")
		notify(t, a, raw, 200)
		active("new", true)
		notify(t, a, logoutToken(map[string]any{"sid": nil, "sub": "subject", "jti": "all"}), 200)
		active("second", false)
		active("new", false)
		active("different", true)
		active("ldap", true)
	})
	t.Run("HA", func(t *testing.T) {
		dsn := os.Getenv("AGEUI_TEST_HA_DSN")
		if dsn == "" {
			t.Skip("requires disposable PostgreSQL")
		}
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		if _, err = db.Exec("CREATE TEMP TABLE ageui_ha_oidc(cluster text,digest bytea,expires timestamptz, PRIMARY KEY(cluster,digest)); CREATE TEMP TABLE ageui_ha_session(cluster text,digest bytea,username text,expires timestamptz,oidc_sub text,oidc_sid text,refresh_at timestamptz,refresh_data text,login_method text,login_ip text,device text,last_seen timestamptz,signed_in timestamptz,email_address text,email_source text,profile_email text,mapping_ids text)"); err != nil {
			t.Fatal(err)
		}
		a, b := replica(), replica()
		for _, r := range []*application{a, b} {
			r.mailer = &mailer{cfg: emailConfig{claim: "email", source: "auto"}}
			r.ha = &haCluster{db: db, cluster: "test"}
			r.ha.markSynced()
		}
		if _, err := db.Exec(strings.Replace(blockSchema, "CREATE TABLE", "CREATE TEMP TABLE", 1)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(strings.Replace(mappingSchema, "CREATE TABLE", "CREATE TEMP TABLE", 1)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO ageui_role_mappings(cluster_id,source,external_name,roles,enabled) VALUES('test','oidc.groups','team','{administrator}',true)`); err != nil {
			t.Fatal(err)
		}
		for _, app := range []*application{a, b} {
			app.shares = &jobShareStore{db: db, postgres: true, cluster: "test"}
		}
		path, c := start(a, "renew")
		res := get(b, path, c)
		if len(res.Cookies()) != 2 {
			t.Fatalf("HA callback: %s", res.Header.Get("Location"))
		}
		if owner, ok, err := a.lookupSession(context.Background(), res.Cookies()[1].Value); err != nil || !ok || owner != "alice" {
			t.Fatal("HA session")
		}
		if email, address, err := a.sessionEmail(t.Context(), res.Cookies()[1].Value); err != nil || address != "alice@example.org" || email.Address != "alice@example.org" {
			t.Fatal(email, err)
		}
		var stored string
		if err = db.QueryRow("UPDATE ageui_ha_session SET refresh_at=now()-interval '1 second' RETURNING refresh_data").Scan(&stored); err != nil || strings.Contains(stored, "rotate") || stored == "" {
			t.Fatal("stored refresh", err)
		}
		before := rotations.Load()
		for _, instance := range []*application{a, b} {
			if _, ok, err := instance.lookupSession(t.Context(), res.Cookies()[1].Value); err != nil || !ok {
				t.Fatal("shared refresh", err)
			}
		}
		var matched sessionMappings
		if _, ok, err := a.readMappedSession(t.Context(), res.Cookies()[1].Value, true, &matched); err != nil || !ok || matched.ids != "1" {
			t.Fatal("HA mapping", matched, err)
		}
		if rotations.Load() != before+1 {
			t.Fatal("HA rotation count")
		}
		// Switch membership on the request doing the rotation, then read on its peer.
		if _, err := db.Exec("INSERT INTO ageui_role_mappings(cluster_id,source,external_name,roles,enabled) VALUES('test','oidc.roles','review','{user}',true)"); err != nil {
			t.Fatal(err)
		}
		cookie := res.Cookies()[1].Value
		var entry session
		if err := db.QueryRow("SELECT username,oidc_sub,coalesce(oidc_sid,''),refresh_data FROM ageui_ha_session").Scan(&entry.username, &entry.binding.subject, &entry.binding.sid, &entry.refresh); err != nil {
			t.Fatal(err)
		}
		grant, err := a.sso.openGrant(cookie, entry)
		if err != nil {
			t.Fatal(err)
		}
		grant.Token = "valid"
		grant.Due = time.Now().Add(-time.Second)
		if err := a.sso.sealGrant(cookie, &entry, grant); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE ageui_ha_session SET refresh_at=$1,refresh_data=$2", entry.refreshAt, entry.refresh); err != nil {
			t.Fatal(err)
		}
		for _, instance := range []*application{b, a} {
			var current sessionMappings
			if _, ok, err := instance.readMappedSession(t.Context(), cookie, true, &current); err != nil || !ok || current.ids != "2" {
				t.Fatal("refreshed HA mapping", current, err)
			}
		}
		if get(a, path, c).Header.Get("Location") != "/login?sso=invalid_state" {
			t.Fatal("HA replay")
		}
		raw := logoutToken(map[string]any{"sub": "subject"})
		notify(t, a, raw, 200)
		if _, ok, err := b.lookupSession(context.Background(), res.Cookies()[1].Value); err != nil || ok {
			t.Fatal("HA logout", err)
		}
		path, c = start(b, "ok")
		next := get(a, path, c).Cookies()[1].Value
		notify(t, b, raw, 200)
		if _, ok, err := a.lookupSession(context.Background(), next); err != nil || !ok {
			t.Fatal("HA logout replay", err)
		}
		checkActiveSessions(t, a, b)
		b.shares = &jobShareStore{db: db, postgres: true, cluster: b.ha.cluster}
		b.adminUsers = map[string]bool{"alice": true}
		b.auditDays = 90
		for _, init := range []func(context.Context) error{b.shares.initAppRoles, b.shares.ensureInbox, b.shares.initAudit} {
			if err := init(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		checkAdminSessions(t, a, b)
		if _, err := db.Exec(`INSERT INTO ageui_account_blocks(cluster_id,username,generation,blocked) VALUES('test','alice',1,true)`); err != nil {
			t.Fatal(err)
		}
		path, c = start(a, "ok")
		if res := get(b, path, c); res.Header.Get("Location") != "/login?sso=account_blocked" {
			t.Fatal("blocked OIDC", res.StatusCode, res.Header.Get("Location"))
		}
	})
	cfg.mode = "both"
	cfg.issuer = issuer + "/offline"
	both := replica()
	both.authenticate = func(user, password string, groups memberships) (bool, string, error) { return true, "", nil }
	if res := get(both, "/api/auth/oidc/login"); res.Header.Get("Location") != "/login?sso=unavailable" {
		t.Fatal("discovery error")
	}
	if res := post(both); res.Code != 204 {
		t.Fatal(res.Code)
	}
}

func TestLogoutModes(t *testing.T) {
	const origin = "https://ageui.example.org"
	for _, tc := range []struct {
		mode, method               string
		forget, endpoint, redirect bool
	}{
		{"optional", "oidc", false, true, false},
		{"optional", "oidc", true, true, true},
		{"local", "oidc", true, true, false},
		{"always", "oidc", false, true, true},
		{"always", "ldap", true, true, false},
		{"always", "oidc", true, false, false},
		{"optional", "oidc", true, false, false},
	} {
		app := &application{origin: origin, sso: &oidcLogin{cfg: oidcConfig{logoutMode: tc.mode}}}
		target := ""
		if tc.endpoint {
			target = "https://id.example.org/logout"
		}
		app.sso.logoutTarget.Store(&target)
		token := tc.method + ".session"
		app.sessions.start(token, "alice", time.Now().Add(time.Hour))
		path := "/api/logout"
		if tc.forget {
			path += "?forget=1"
		}
		r := httptest.NewRequest("POST", origin+path, nil)
		r.Header.Set("Origin", origin)
		r.AddCookie(app.cookie(token, 0))
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if _, ok := app.sessions.owner(token); ok || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge != -1 {
			t.Fatal("local session not cleared", tc)
		}
		if tc.redirect {
			var data struct{ Redirect string }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Redirect != target {
				t.Fatal(tc, w.Code, w.Body.String())
			}
		} else if w.Code != 204 {
			t.Fatal(tc, w.Code)
		}
	}
}
