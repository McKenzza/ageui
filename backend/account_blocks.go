package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const blockPath = "/api/admin/users/block"

// Keep the generation after expiry and manual release. A process holding
// local sessions may have been idle throughout the entire block.
const blockSchema = `CREATE TABLE IF NOT EXISTS ageui_account_blocks(
 cluster_id TEXT NOT NULL, username TEXT NOT NULL, generation BIGINT NOT NULL,
 blocked BOOLEAN NOT NULL, until_at TIMESTAMPTZ, PRIMARY KEY(cluster_id,username))`

var errBlockLookup = errors.New("account status unavailable")
var errBlocked = errors.New("account blocked")

type blockReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func blockState(ctx context.Context, db blockReader, cluster, name string) (int64, bool, error) {
	var generation int64
	var blocked bool
	err := db.QueryRowContext(ctx, `SELECT generation,blocked AND (until_at IS NULL OR until_at>now())
 FROM ageui_account_blocks WHERE cluster_id=$1 AND username=$2`, cluster, name).Scan(&generation, &blocked)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return generation, blocked, err
}

// Serialize HA session creation with blocking, including the first block
// when there is no account row to lock yet.
func lockAccount(ctx context.Context, tx *sql.Tx, cluster, name string) error {
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))", cluster, name)
	return err
}

func (a *application) serveBlock(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var in struct {
		Name     string     `json:"name"`
		Action   string     `json:"action"`
		Reason   string     `json:"reason"`
		Revision string     `json:"revision"`
		Until    *time.Time `json:"until"`
	}
	invalid := func() {
		writeError(w, 400, "invalid_block", "Проверьте логин, срок и причину.")
	}
	failure := func() {
		writeError(w, 503, "unavailable", "Не удалось изменить блокировку.")
	}
	stale := func() { writeError(w, 409, "stale", "Обновите список пользователей.") }
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		invalid()
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	block := in.Action == "block"
	badName := in.Name == "" || len(in.Name) > 255 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0
	badReason := in.Reason == "" || len([]rune(in.Reason)) > 300 || strings.IndexFunc(in.Reason, unicode.IsControl) >= 0
	badTerm := in.Until != nil && (!block || !in.Until.After(time.Now()) || in.Until.UTC().Year() > 9999)
	if badName || badReason || badTerm || (!block && in.Action != "unblock") {
		invalid()
		return
	}
	if owner == in.Name || a.adminUsers[in.Name] {
		writeError(w, 403, "protected_user", "Защищённая учётная запись.")
		return
	}
	s := a.shares
	if s.ensureInbox(ctx) != nil {
		failure()
		return
	}
	users, err := a.listAdminUsers(ctx, in.Name)
	if err != nil {
		failure()
		return
	}
	if len(users) == 0 || users[0].Name != in.Name {
		writeError(w, 404, "unknown_user", "Пользователь не найден.")
		return
	}
	if !a.confirmPermission(w, r, owner, adminUsersManage) {
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		failure()
		return
	}
	defer tx.Rollback()
	if lockAccount(ctx, tx, s.cluster, in.Name) != nil {
		failure()
		return
	}
	generation, active, err := blockState(ctx, tx, s.cluster, in.Name)
	if err != nil {
		failure()
		return
	}
	if in.Revision != strconv.FormatInt(generation, 10) || block == active {
		stale()
		return
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ageui_account_blocks(cluster_id,username,generation,blocked,until_at)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(cluster_id,username) DO UPDATE SET
 generation=excluded.generation,blocked=excluded.blocked,until_at=excluded.until_at`, s.cluster, in.Name, generation+1, block, in.Until)
	if err != nil {
		failure()
		return
	}
	if block && a.ha != nil {
		if _, err = tx.ExecContext(ctx, "DELETE FROM ageui_ha_session WHERE cluster=$1 AND username=$2", a.ha.cluster, in.Name); err != nil {
			failure()
			return
		}
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Action = "users." + in.Action
		aw.entry.Object = in.Name
		aw.entry.Reason = in.Reason
		term := "permanent"
		if block {
			if in.Until != nil {
				term = in.Until.UTC().Format(time.RFC3339)
			}
			aw.entry.After = term
		} else {
			if users[0].BlockedUntil != nil {
				term = users[0].BlockedUntil.UTC().Format(time.RFC3339)
			}
			aw.entry.Before = term
		}
	}
	if err := tx.Commit(); err != nil {
		failure()
		return
	}
	if block && a.ha == nil {
		a.sessions.entries.Range(func(key, value any) bool {
			entry := value.(session)
			if entry.username == in.Name && entry.generation <= generation {
				a.sessions.delete(key.(string))
			}
			return true
		})
	}
	w.WriteHeader(204)
}
