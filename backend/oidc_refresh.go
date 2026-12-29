package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type refreshGrant struct {
	Token, Nonce string
	Audience     []string
	HasAZP       bool
	Due, Retry   time.Time
}

func refreshDeadline(access, id time.Time) time.Time {
	if access.IsZero() || !id.IsZero() && id.Before(access) {
		return id
	}
	return access
}

func (e session) due() bool { return !e.refreshAt.IsZero() && !time.Now().Before(e.refreshAt) }

// The database contains only the cookie digest. Derive a separate key per
// session so a database backup alone cannot be used to recover refresh tokens.
func (s *oidcLogin) grantCipher(cookie string, e session) (cipher.AEAD, error) {
	info, _ := json.Marshal([]string{"ageui-oidc-refresh-v1", s.cfg.issuer, s.cfg.clientID, s.cfg.claim, e.username, e.binding.subject, e.binding.sid})
	key, err := hkdf.Key(sha256.New, []byte(cookie), []byte(s.oauth.ClientSecret), string(info), 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *oidcLogin) sealGrant(cookie string, e *session, g refreshGrant) error {
	c, err := s.grantCipher(cookie, *e)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	e.refresh = base64.RawStdEncoding.EncodeToString(c.Seal(nil, nil, raw, nil))
	e.refreshAt = g.Due
	return nil
}

func (s *oidcLogin) openGrant(cookie string, e session) (refreshGrant, error) {
	var g refreshGrant
	c, err := s.grantCipher(cookie, e)
	if err != nil {
		return g, err
	}
	data, err := base64.RawStdEncoding.DecodeString(e.refresh)
	if err != nil {
		return g, err
	}
	raw, err := c.Open(nil, nil, data, nil)
	if err != nil {
		return g, err
	}
	err = json.Unmarshal(raw, &g)
	return g, err
}

var errRefreshUnavailable = errors.New("OIDC refresh temporarily unavailable")
var errRefreshRejected = errors.New("OIDC refresh rejected")

func (s *oidcLogin) renewGrant(ctx context.Context, e session, g *refreshGrant) (memberships, error) {
	ctx = oidc.ClientContext(ctx, s.client)
	config, verify, err := s.discover(ctx)
	if err != nil {
		return nil, errRefreshUnavailable
	}
	// Avoid OAuth auto-detection replaying a rotating token on a network failure.
	if config.Endpoint.AuthStyle == oauth2.AuthStyleAutoDetect {
		config.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
	}
	previous := &oauth2.Token{RefreshToken: g.Token}
	token, err := config.TokenSource(ctx, previous).Token()
	var authErr *oauth2.RetrieveError
	if errors.As(err, &authErr) && authErr.ErrorCode == "invalid_client" && config.Endpoint.AuthStyle == oauth2.AuthStyleInHeader {
		config.Endpoint.AuthStyle = oauth2.AuthStyleInParams
		token, err = config.TokenSource(ctx, previous).Token()
	}
	if err != nil {
		var failure *oauth2.RetrieveError
		if errors.As(err, &failure) && failure.ErrorCode == "invalid_grant" {
			return nil, errRefreshRejected
		}
		return nil, errRefreshUnavailable
	}
	// OIDC permits refresh responses without a new ID token. If present it
	// must still describe the original identity and client.
	var expiry time.Time
	var groups memberships
	if value := token.Extra("id_token"); value != nil {
		raw, _ := value.(string)
		id, err := verify.Verify(ctx, raw)
		if err != nil || id.Issuer != s.cfg.issuer || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) || s.identifier("sub", id.Subject) != e.binding.subject || id.Nonce != "" && id.Nonce != g.Nonce {
			return nil, errRefreshRejected
		}
		slices.Sort(id.Audience)
		slices.Sort(g.Audience)
		if !slices.Equal(id.Audience, g.Audience) || id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
			return nil, errRefreshRejected
		}
		var claims map[string]any
		if id.Claims(&claims) != nil {
			return nil, errRefreshRejected
		}
		if azp, ok := claims["azp"]; ok != g.HasAZP || ok && azp != s.cfg.clientID {
			return nil, errRefreshRejected
		}
		if user, ok := claims[s.cfg.claim]; ok && user != e.username {
			return nil, errRefreshRejected
		}
		if sid, ok := claims["sid"]; ok {
			value, _ := sid.(string)
			if value == "" || s.identifier("sid", value) != e.binding.sid {
				return nil, errRefreshRejected
			}
		}
		groups = oidcMemberships(claims, s.cfg.clientID)
		expiry = id.Expiry
	}
	g.Due = refreshDeadline(token.Expiry, expiry)
	if g.Due.IsZero() {
		g.Due = time.Now().Add(5 * time.Minute)
	}
	if !g.Due.After(time.Now()) {
		return nil, errRefreshRejected
	}
	g.Token = token.RefreshToken
	g.Retry = time.Time{}
	return groups, nil
}

type refreshFlight struct {
	done chan struct{}
	err  error
}

// Complete an in-flight rotation even if the initiating browser request is
// cancelled. Other requests for this session share the result.
func (a *application) refreshSession(ctx context.Context, token string, m *sessionMappings) (string, bool, error) {
	flight := &refreshFlight{done: make(chan struct{})}
	current, waiting := a.sessions.refreshing.LoadOrStore(token, flight)
	if waiting {
		flight = current.(*refreshFlight)
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-flight.done:
		}
	} else {
		defer a.sessions.refreshing.Delete(token)
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		flight.err = a.rotateGrant(work, token)
		close(flight.done)
	}
	if flight.err != nil {
		return "", false, flight.err
	}
	return a.readMappedSession(ctx, token, false, m)
}

func (a *application) rotateGrant(ctx context.Context, token string) error {
	var old session
	var tx *sql.Tx
	digest := sha256.Sum256([]byte(token))
	if a.ha == nil {
		v, ok := a.sessions.entries.Load(token)
		if !ok {
			return nil
		}
		old = v.(session)
	} else {
		var err error
		tx, err = a.ha.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Serialize only refreshers, leaving logout free to delete the session.
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", int64(binary.BigEndian.Uint64(digest[:]))); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT username,expires,oidc_sub,COALESCE(oidc_sid,''),refresh_at,refresh_data,coalesce(mapping_ids,'') FROM ageui_ha_session WHERE cluster=$1 AND digest=$2 AND expires>now() AND refresh_at IS NOT NULL`, a.ha.cluster, digest[:]).Scan(&old.username, &old.expiresAt, &old.binding.subject, &old.binding.sid, &old.refreshAt, &old.refresh, &old.mappingIDs)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if !old.due() || !time.Now().Before(old.expiresAt) {
		return nil
	}
	next := old
	result := errRefreshRejected
	if s := a.sso; s != nil && s.cfg.refresh {
		if grant, err := s.openGrant(token, old); err == nil && grant.Token != "" {
			if time.Now().Before(grant.Retry) {
				return errRefreshUnavailable
			}
			var groups memberships
			groups, result = s.renewGrant(ctx, old, &grant)
			// A missing ID token carries no membership update. A verified
			// ID token without matching claims clears all previous matches.
			if result == nil && groups != nil {
				var rules []roleMapping
				if tx != nil && a.shares != nil && a.shares.postgres {
					rules, err = a.shares.queryMappings(ctx, tx, "")
				} else {
					rules, err = a.shares.mappings(ctx, "")
				}
				if err != nil {
					return err
				}
				next.mappingIDs = groups.match(rules)
			}
			if result == errRefreshUnavailable {
				grant.Retry = time.Now().Add(10 * time.Second)
			}
			if result != errRefreshRejected {
				if err = s.sealGrant(token, &next, grant); err != nil {
					return err
				}
			}
		}
	}
	if tx == nil {
		if result == errRefreshRejected {
			a.sessions.entries.CompareAndDelete(token, old)
		} else {
			a.sessions.entries.CompareAndSwap(token, old, next)
		}
	} else {
		var err error
		if result == errRefreshRejected {
			_, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND digest=$2", a.ha.cluster, digest[:])
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE ageui_ha_session SET refresh_at=$3,refresh_data=$4,mapping_ids=NULLIF($5,'') WHERE cluster=$1 AND digest=$2", a.ha.cluster, digest[:], next.refreshAt, next.refresh, next.mappingIDs)
		}
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	outcome := "success"
	if result == errRefreshRejected {
		outcome = "rejected"
	} else if result != nil {
		outcome = "unavailable"
	}
	slog.InfoContext(ctx, "oidc_refresh", "result", outcome)
	if result == errRefreshUnavailable {
		return result
	}
	return nil
}
