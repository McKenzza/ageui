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

func (a *application) lookupSession(ctx context.Context, token string) (username string, authenticated bool, opErr error) {
	if a.ha != nil && a.monitor != nil {
		defer a.monitor.observeDB("session_read", time.Now(), &opErr)
	}
	if token == "" {
		return "", false, nil
	}
	if a.ha == nil {
		owner, ok := a.sessions.owner(token)
		return owner, ok, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	digest := sha256.Sum256([]byte(token))
	var owner string
	err := a.ha.db.QueryRowContext(ctx, `SELECT username FROM ageui_ha_session WHERE cluster=$1 AND digest=$2 AND expires>now()`, a.ha.cluster, digest[:]).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return owner, err == nil, err
}

func (a *application) sessionValid(w http.ResponseWriter, r *http.Request, token string) bool {
	_, ok, err := a.lookupSession(r.Context(), token)
	if err != nil {
		haUnavailable(w)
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
	if old != "" {
		digest := sha256.Sum256([]byte(old))
		if _, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND digest=$2", a.ha.cluster, digest[:]); err != nil {
			return err
		}
	}
	if next != "" {
		digest := sha256.Sum256([]byte(next))
		if _, err = tx.ExecContext(ctx, "INSERT INTO ageui_ha_session(cluster,digest,username,expires,oidc_sub,oidc_sid) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''))", a.ha.cluster, digest[:], entry.username, entry.expiresAt, entry.binding.subject, entry.binding.sid); err != nil {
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
