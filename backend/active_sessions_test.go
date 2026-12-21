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
		if !a.issueSession(w, r, "", user, "", oidcBinding{}, nil, false) {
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
