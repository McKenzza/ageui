package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	flowCookie = "__Host-ageui_oidc"
	flowTTL    = 5 * time.Minute
)

type oidcLogin struct {
	returnURL    string
	logoutTarget atomic.Pointer[string] // nil until the first successful discovery on this replica
	cfg          oidcConfig
	client       *http.Client
	discovery    sync.Mutex
	oauth        oauth2.Config
	verifier     *oidc.IDTokenVerifier
	retryAt      time.Time
	discoveryErr error
	attempts     requestCounter[string]
	mu           sync.Mutex
	revoked      map[string]time.Time
	pending      map[[32]byte]time.Time
	sweep        time.Time
}

// Only the browser holds the verifier and nonce. The digest binds both to the
// state and prevents replay even when the callback reaches another replica.
func (a *application) oidcTransaction(ctx context.Context, state, proof string, create bool) (bool, error) {
	digest := sha256.Sum256([]byte(state + "." + proof))
	if h := a.ha; h != nil {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if create {
			_, err := h.db.ExecContext(ctx, "INSERT INTO ageui_ha_oidc(cluster,digest,expires) VALUES($1,$2,now()+$3 * interval '1 second')", h.cluster, digest[:], flowTTL.Seconds())
			return err == nil, err
		}
		res, err := h.db.ExecContext(ctx, "DELETE FROM ageui_ha_oidc WHERE cluster=$1 AND digest=$2 AND expires>now()", h.cluster, digest[:])
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		return n == 1, err
	}
	s := a.sso
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !create {
		expires := s.pending[digest]
		delete(s.pending, digest)
		return now.Before(expires), nil
	}
	if !now.Before(s.sweep) {
		maps.DeleteFunc(s.pending, func(_ [32]byte, until time.Time) bool { return !now.Before(until) })
		s.sweep = now.Add(time.Minute)
	}
	if len(s.pending) >= maxLoginKeys {
		return false, errors.New("too many pending logins")
	}
	s.pending[digest] = now.Add(flowTTL)
	return true, nil
}

func setFlowCookie(w http.ResponseWriter, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}

func (a *application) authRoute(w http.ResponseWriter, r *http.Request, old string, signedIn bool) bool {
	s := a.sso
	if r.URL.Path == "/api/auth/config" {
		c := oidcConfig{mode: "ldap"}
		if s != nil {
			c = s.cfg
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"mode": c.mode, "provider": c.name, "autoRedirect": c.auto, "signedIn": signedIn})
		return true
	}
	if s == nil || (r.URL.Path != "/api/auth/oidc/login" && r.URL.Path != oidcCallback) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), s.client), 12*time.Second)
	defer cancel()
	start := time.Now()
	var result string
	if r.URL.Path == oidcCallback {
		result = a.completeOIDC(ctx, w, r, old)
	} else {
		result = a.beginOIDC(ctx, w, r)
	}
	if result != "started" {
		a.monitor.login(result)
		if a.monitor != nil {
			a.monitor.oidcLogin.WithLabelValues(result).Inc()
			a.monitor.oidcDuration.Observe(time.Since(start).Seconds())
		}
		if result != "session_error" {
			http.Redirect(w, r, "/login?sso="+result, http.StatusSeeOther)
		}
	}
	a.limits.securityLog(r).InfoContext(r.Context(), "oidc_login", "result", result)
	return true
}

func (a *application) beginOIDC(ctx context.Context, w http.ResponseWriter, r *http.Request) string {
	s := a.sso
	if l := a.limits; l != nil {
		ip := clientIP(r, l.proxies).String()
		limit := a.logins.config.perIP
		if s.attempts.take(ip, limit, time.Now()) > 0 {
			return "rate_limited"
		}
		if l.ha != nil {
			_, wait, err := l.ha.reserve(ctx, "oidc", ip, limit)
			if err != nil {
				return "unavailable"
			}
			if wait > 0 {
				return "rate_limited"
			}
		}
	}
	config, _, err := s.discover(ctx)
	if err != nil {
		return "unavailable"
	}
	state, nonce, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	proof := verifier + "." + nonce
	if ok, err := a.oidcTransaction(ctx, state, proof, true); err != nil || !ok {
		return "unavailable"
	}
	setFlowCookie(w, proof, int(flowTTL.Seconds()))
	http.Redirect(w, r, config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusSeeOther)
	return "started"
}

func (a *application) completeOIDC(ctx context.Context, w http.ResponseWriter, r *http.Request, old string) string {
	s := a.sso
	q, err := url.ParseQuery(r.URL.RawQuery)
	cookie, cookieErr := r.Cookie(flowCookie)
	if err != nil || cookieErr != nil || len(q["state"]) != 1 || len(q.Get("state")) != 43 {
		return "invalid_state"
	}
	ok, err := a.oidcTransaction(ctx, q.Get("state"), cookie.Value, false)
	if err != nil {
		return "unavailable"
	}
	if !ok {
		return "invalid_state"
	}
	setFlowCookie(w, "", -1)
	if q.Has("error") {
		return "denied"
	}
	if len(q["code"]) != 1 || q.Get("code") == "" || (q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != s.cfg.issuer)) {
		return "invalid_response"
	}
	config, verify, err := s.discover(ctx)
	if err != nil {
		return "unavailable"
	}
	verifier, nonce, _ := strings.Cut(cookie.Value, ".")
	token, err := config.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return "exchange_failed"
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := verify.Verify(ctx, raw)
	if err != nil || id.Nonce != nonce || id.Subject == "" || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) {
		return "invalid_token"
	}
	if id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return "invalid_token"
	}
	var claims map[string]any
	if id.Claims(&claims) != nil {
		return "invalid_token"
	}
	azp, present := claims["azp"]
	if (present || len(id.Audience) > 1) && azp != s.cfg.clientID {
		return "invalid_token"
	}
	user, _ := claims[s.cfg.claim].(string)
	if !oidcUsername.MatchString(user) {
		return "invalid_username"
	}
	sid, valid := claims["sid"].(string)
	if _, present := claims["sid"]; present && (!valid || sid == "") {
		return "invalid_token"
	}
	var grant *refreshGrant
	if s.cfg.refresh && token.RefreshToken != "" {
		grant = &refreshGrant{Token: token.RefreshToken, Nonce: id.Nonce, Audience: id.Audience, HasAZP: present, Due: refreshDeadline(token.Expiry, id.Expiry)}
	}
	var address string
	if a.mailer != nil && claims["email_verified"] == true {
		address, _ = claims[a.mailer.cfg.claim].(string)
	}
	if !a.issueSession(w, r, old, user, address, s.binding(id.Subject, sid), grant, false) {
		return "session_error"
	}
	return "success"
}

// No case folding, domain stripping or email fallback: the claim is the owner.
var oidcUsername = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,254}$`)
