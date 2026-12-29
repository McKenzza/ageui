package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

func (a *application) lookupSession(ctx context.Context, token string) (string, bool, error) {
	return a.readSession(ctx, token, true)
}

func (a *application) readSession(ctx context.Context, token string, renew bool) (username string, authenticated bool, opErr error) {
	return a.readMappedSession(ctx, token, renew, new(sessionMappings))
}
func (a *application) readMappedSession(ctx context.Context, token string, renew bool, m *sessionMappings) (username string, authenticated bool, opErr error) {
	if a.ha != nil && a.monitor != nil {
		defer a.monitor.observeDB("session_read", time.Now(), &opErr)
	}
	if token == "" {
		return "", false, nil
	}
	if a.ha == nil {
		entry, ok := a.sessions.load(token)
		if !ok {
			return "", false, nil
		}
		if s := a.shares; s != nil && s.postgres {
			dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			generation, blocked, err := blockState(dbCtx, s.db, s.cluster, entry.username)
			if err != nil {
				return "", false, errBlockLookup
			}
			if blocked || generation != entry.generation {
				a.sessions.delete(token)
				return "", false, nil
			}
		}
		m.ids = entry.mappingIDs
		if renew && entry.due() {
			return a.refreshSession(ctx, token, m)
		}
		if entry.info != nil {
			entry.info.last.Store(time.Now().Unix())
		}
		return entry.username, true, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	digest := sha256.Sum256([]byte(token))
	var owner string
	var due, seen sql.NullTime
	err := a.ha.db.QueryRowContext(dbCtx, `SELECT username,refresh_at,last_seen,coalesce(mapping_ids,'') FROM ageui_ha_session WHERE cluster=$1 AND digest=$2 AND expires>now()`, a.ha.cluster, digest[:]).Scan(&owner, &due, &seen, &m.ids)
	if err == nil && renew && due.Valid && !time.Now().Before(due.Time) {
		return a.refreshSession(ctx, token, m)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err == nil && (!seen.Valid || time.Since(seen.Time) >= time.Minute) {
		// Activity metadata is best effort. Never invalidate a session on a failed touch.
		_, _ = a.ha.db.ExecContext(dbCtx, `UPDATE ageui_ha_session SET last_seen=now() WHERE cluster=$1 AND digest=$2 AND (last_seen IS NULL OR last_seen<=now()-interval '1 minute')`, a.ha.cluster, digest[:])
	}
	return owner, err == nil, err
}

func sessionUnavailable(w http.ResponseWriter, err error) {
	if err == errBlockLookup {
		permissionResult(w, false, err)
		return
	}
	if errors.Is(err, errRefreshUnavailable) {
		w.Header().Set("Retry-After", "10")
		writeError(w, 503, "oidc_unavailable", "Сервис SSO временно недоступен.")
		return
	}
	haUnavailable(w)
}

func (a *application) sessionValid(w http.ResponseWriter, r *http.Request, token string) bool {
	_, ok, err := a.lookupSession(r.Context(), token)
	if err != nil {
		sessionUnavailable(w, err)
		return false
	}
	if !ok {
		a.monitor.deny("session")
		writeError(w, http.StatusUnauthorized, "unauthorized", "Войдите в систему.")
	}
	return ok
}

func (a *application) rotateSession(ctx context.Context, old, next string, entry session) (opErr error) {
	if a.ha != nil && a.monitor != nil {
		defer a.monitor.observeDB("session_write", time.Now(), &opErr)
	}
	if a.ha == nil {
		if s := a.shares; next != "" && s != nil && s.postgres {
			dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			generation, blocked, err := blockState(dbCtx, s.db, s.cluster, entry.username)
			if err != nil {
				return err
			}
			if blocked {
				return errBlocked
			}
			entry.generation = generation
		}
		a.sessions.delete(old)
		if next != "" {
			a.sessions.entries.Store(next, entry)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := a.ha.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s := a.shares; next != "" && s != nil && s.postgres {
		if err := lockAccount(ctx, tx, s.cluster, entry.username); err != nil {
			return err
		}
		_, blocked, err := blockState(ctx, tx, s.cluster, entry.username)
		if err != nil {
			return err
		}
		if blocked {
			return errBlocked
		}
	}
	if old != "" {
		digest := sha256.Sum256([]byte(old))
		if _, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND digest=$2", a.ha.cluster, digest[:]); err != nil {
			return err
		}
	}
	if next != "" {
		var due sql.NullTime
		if entry.refresh != "" {
			due = sql.NullTime{Time: entry.refreshAt, Valid: true}
		}
		digest := sha256.Sum256([]byte(next))
		info := entry.info
		if info == nil {
			info = &sessionInfo{started: time.Now()}
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO ageui_ha_session(cluster,digest,username,expires,oidc_sub,oidc_sid,refresh_at,refresh_data,login_method,login_ip,device,last_seen,signed_in,email_address,email_source,profile_email,mapping_ids) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,NULLIF($8,''),$9,$10,$11,$12,$12,NULLIF($13,''),NULLIF($14,''),NULLIF($15,''),NULLIF($16,''))", a.ha.cluster, digest[:], entry.username, entry.expiresAt, entry.binding.subject, entry.binding.sid, due, entry.refresh, info.method, info.ip, info.device, info.started, entry.email.Address, entry.email.Source, entry.profileEmail, entry.mappingIDs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h *haCluster) expireSessions(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		cleanup, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := workerExec(cleanup, h.db, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND expires<=now()", h.cluster)
		if err == nil {
			_, err = workerExec(cleanup, h.db, "DELETE FROM ageui_ha_limit WHERE cluster=$1 AND expires<=now()", h.cluster)
		}
		if err == nil {
			_, err = workerExec(cleanup, h.db, "DELETE FROM ageui_admin_confirmation WHERE cluster=$1 AND expires<=now()", h.cluster)
		}
		if err == nil {
			_, err = workerExec(cleanup, h.db, "DELETE FROM ageui_ha_oidc WHERE cluster=$1 AND expires<=now()", h.cluster)
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("ha_session_cleanup_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
