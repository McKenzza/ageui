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

// Local limits shed bursts before they reach PostgreSQL. The shared window
// prevents clients from multiplying their quota by moving between replicas.
func (h *haCluster) reserve(parent context.Context, scope, key string, limit int) (expires time.Time, wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	digest := sha256.Sum256([]byte(key))

	var now time.Time
	err = h.db.QueryRowContext(ctx, `INSERT INTO ageui_ha_limit AS l(cluster,scope,digest,used,expires)
 VALUES($1,$2,$3,1,now()+interval '1 minute')
 ON CONFLICT(cluster,scope,digest) DO UPDATE SET
 used=CASE WHEN l.expires<=now() THEN 1 ELSE l.used+1 END,
 expires=CASE WHEN l.expires<=now() THEN excluded.expires ELSE l.expires END
 WHERE l.expires<=now() OR l.used<$4
 RETURNING expires,now()`, h.cluster, scope, digest[:], limit).Scan(&expires, &now)
	if errors.Is(err, sql.ErrNoRows) {
		// An exhausted window must not consume another reservation.
		err = h.db.QueryRowContext(ctx, "SELECT expires,now() FROM ageui_ha_limit WHERE cluster=$1 AND scope=$2 AND digest=$3", h.cluster, scope, digest[:]).Scan(&expires, &now)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		wait = max(time.Second, expires.Sub(now))
	}
	return
}

func (l *apiLimits) sharedLimited(w http.ResponseWriter, r *http.Request, scope, key string, limit int) bool {
	if l.ha == nil {
		return false
	}
	_, wait, err := l.ha.reserve(r.Context(), scope, key, limit)
	if err != nil {
		haUnavailable(w)
		return true
	}
	return l.rateLimited(w, r, scope, wait)
}

// Reserve a failure before LDAP bind. Return it only for the same window on
// success or a directory error. A crashed process costs at most one minute.
func (h *haCluster) releaseLogin(user [32]byte, expires time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	digest := sha256.Sum256(user[:])
	if _, err := h.db.ExecContext(ctx, `UPDATE ageui_ha_limit SET used=greatest(0,used-1)
 WHERE cluster=$1 AND scope='login_account' AND digest=$2 AND expires=$3`, h.cluster, digest[:], expires); err != nil {
		slog.Warn("ha_login_reservation_release_failed")
	}
}
