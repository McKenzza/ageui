package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"mime"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	backchannelPath = "/api/auth/oidc/backchannel-logout"
	logoutEvent     = "http://schemas.openid.net/event/backchannel-logout"
	logoutWindow    = 5 * time.Minute
)

// Never persist the ID token or expose provider identifiers in the session cookie.
type oidcBinding struct{ subject, sid string }

func (s *oidcLogin) identifier(kind, value string) string {
	if value == "" {
		return ""
	}
	data, _ := json.Marshal([4]string{s.cfg.issuer, s.cfg.clientID, kind, value})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *oidcLogin) binding(subject, sid string) oidcBinding {
	return oidcBinding{s.identifier("sub", subject), s.identifier("sid", sid)}
}

func (s *oidcLogin) logoutClaims(id *oidc.IDToken, now time.Time) (oidcBinding, string, bool) {
	var claims map[string]any
	if id.Issuer != s.cfg.issuer || id.IssuedAt.Before(now.Add(-logoutWindow)) || id.IssuedAt.After(now.Add(time.Minute)) || !id.Expiry.After(id.IssuedAt) || id.Claims(&claims) != nil {
		return oidcBinding{}, "", false
	}
	if _, present := claims["nonce"]; present {
		return oidcBinding{}, "", false
	}
	if azp, present := claims["azp"]; (present || len(id.Audience) > 1) && azp != s.cfg.clientID {
		return oidcBinding{}, "", false
	}
	events, _ := claims["events"].(map[string]any)
	if _, ok := events[logoutEvent].(map[string]any); !ok {
		return oidcBinding{}, "", false
	}
	jti, _ := claims["jti"].(string)
	sub, _ := claims["sub"].(string)
	sid, _ := claims["sid"].(string)
	// Malformed selectors must never broaden a targeted logout to the whole account.
	_, hasSID := claims["sid"]
	_, hasSub := claims["sub"]
	if jti == "" || (!hasSID && !hasSub) || hasSID && sid == "" || hasSub && sub == "" {
		return oidcBinding{}, "", false
	}
	return s.binding(sub, sid), s.identifier("jti", jti), true
}

func (a *application) backchannelLogout(w http.ResponseWriter, r *http.Request) {
	result := "invalid"
	defer func() { a.limits.securityLog(r).InfoContext(r.Context(), "oidc_backchannel_logout", "result", result) }()
	invalid := func() { writeJSON(w, 400, map[string]string{"error": "invalid_request"}) }
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || r.ParseForm() != nil || len(r.PostForm["logout_token"]) != 1 || r.PostForm.Get("logout_token") == "" {
		invalid()
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), a.sso.client), 12*time.Second)
	defer cancel()
	_, verify, err := a.sso.discover(ctx)
	if err != nil {
		result = "unavailable"
		w.WriteHeader(503)
		return
	}
	id, err := verify.Verify(ctx, r.PostForm.Get("logout_token"))
	if err != nil {
		invalid()
		return
	}
	binding, replay, ok := a.sso.logoutClaims(id, time.Now())
	if !ok {
		invalid()
		return
	}
	if err = a.revokeOIDC(ctx, binding, replay); err != nil {
		result = "unavailable"
		w.WriteHeader(503)
		return
	}
	result = "success"
	writeJSON(w, 200, struct{}{})
}

// A retry must succeed without deleting sessions established after the first delivery.
func (a *application) revokeOIDC(ctx context.Context, b oidcBinding, replay string) error {
	if b == (oidcBinding{}) || replay == "" {
		return errors.New("missing logout identifiers")
	}
	until := time.Now().Add(logoutWindow + time.Minute)
	if h := a.ha; h != nil {
		tx, err := h.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Use the existing expiring transaction store. Logout keys have a distinct length.
		res, err := tx.ExecContext(ctx, `INSERT INTO ageui_ha_oidc(cluster,digest,expires) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, h.cluster, []byte(replay), until)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		switch {
		case b.subject == "":
			_, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND oidc_sid=$2", h.cluster, b.sid)
		case b.sid == "":
			_, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND oidc_sub=$2", h.cluster, b.subject)
		default:
			_, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND oidc_sub=$2 AND oidc_sid=$3", h.cluster, b.subject, b.sid)
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	s := a.sso
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(s.revoked, func(_ string, t time.Time) bool { return !now.Before(t) })
	if _, seen := s.revoked[replay]; seen {
		return nil
	}
	if len(s.revoked) >= maxLoginKeys {
		return errors.New("logout replay cache full")
	}
	if s.revoked == nil {
		s.revoked = make(map[string]time.Time)
	}
	a.sessions.entries.Range(func(key, value any) bool {
		entry := value.(session)
		if (b.subject == "" || entry.binding.subject == b.subject) && (b.sid == "" || entry.binding.sid == b.sid) {
			a.sessions.entries.CompareAndDelete(key, entry)
		}
		return true
	})
	s.revoked[replay] = until
	return nil
}
