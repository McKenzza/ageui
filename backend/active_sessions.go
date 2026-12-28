package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type sessionInfo struct {
	method, ip, device string
	started            time.Time
	last               atomic.Int64
}

func (a *application) newSessionInfo(r *http.Request, method string) *sessionInfo {
	info := &sessionInfo{method: method, started: time.Now(), device: sessionDevice(r.UserAgent())}
	if ip := clientIP(r, a.logins.config.proxies); ip.IsValid() {
		info.ip = ip.String()
	}
	info.last.Store(info.started.Unix())
	return info
}

// Keep only a coarse display label. Never store or render the raw User-Agent.
func sessionDevice(agent string) string {
	match := func(patterns ...string) string {
		for i := 0; i < len(patterns); i += 2 {
			if strings.Contains(agent, patterns[i]) {
				return patterns[i+1]
			}
		}
		return ""
	}
	browser := match("Edg/", "Edge", "EdgA/", "Edge", "EdgiOS/", "Edge", "OPR/", "Opera", "SamsungBrowser/", "Samsung Internet", "Firefox/", "Firefox", "FxiOS/", "Firefox", "Chrome/", "Chrome", "CriOS/", "Chrome", "Safari/", "Safari")
	os := match("Android", "Android", "iPhone", "iPhone", "iPad", "iPad", "Windows", "Windows", "CrOS", "ChromeOS", "Macintosh", "macOS", "Linux", "Linux")
	if browser == "" || os == "" {
		return browser + os
	}
	return browser + " · " + os
}

type activeSession struct {
	ID      string    `json:"id"`
	Current bool      `json:"current"`
	Method  string    `json:"method,omitempty"`
	IP      string    `json:"ip,omitempty"`
	Device  string    `json:"device,omitempty"`
	Started time.Time `json:"started,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	Expires time.Time `json:"expires"`
}

// Expose neither the bearer cookie nor the digest used for database lookup.
func publicSessionID(digest []byte) string {
	id := sha256.Sum256(digest)
	return hex.EncodeToString(id[:])
}

func (a *application) listSessions(ctx context.Context, owner, current string) ([]activeSession, error) {
	list := []activeSession{}
	if h := a.ha; h != nil {
		rows, err := h.db.QueryContext(ctx, `SELECT digest,COALESCE(login_method,''),COALESCE(login_ip,''),COALESCE(device,''),signed_in,last_seen,expires FROM ageui_ha_session WHERE cluster=$1 AND username=$2 AND expires>now()`, h.cluster, owner)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var item activeSession
			var digest []byte
			var started, last *time.Time
			if err = rows.Scan(&digest, &item.Method, &item.IP, &item.Device, &started, &last, &item.Expires); err != nil {
				return nil, err
			}
			item.ID = publicSessionID(digest)
			if started != nil {
				item.Started = *started
			}
			if last != nil {
				item.Last = *last
			}
			list = append(list, item)
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	} else {
		now := time.Now()
		a.sessions.entries.Range(func(key, value any) bool {
			e := value.(session)
			if e.username != owner || !now.Before(e.expiresAt) {
				return true
			}
			digest := sha256.Sum256([]byte(key.(string)))
			item := activeSession{ID: publicSessionID(digest[:]), Expires: e.expiresAt}
			if i := e.info; i != nil {
				item.Started, item.Method, item.IP, item.Device = i.started, i.method, i.ip, i.device
				item.Last = time.Unix(i.last.Load(), 0)
			}
			list = append(list, item)
			return true
		})
	}
	for i := range list {
		list[i].Current = list[i].ID == current
	}
	slices.SortFunc(list, func(x, y activeSession) int {
		if x.Current != y.Current {
			if x.Current {
				return -1
			}
			return 1
		}
		if n := y.Last.Compare(x.Last); n != 0 {
			return n
		}
		return strings.Compare(x.ID, y.ID)
	})
	return list, nil
}

func (a *application) endSessions(ctx context.Context, actor, owner, token, target string) (int64, error) {
	if h := a.ha; h != nil {
		digest := sha256.Sum256([]byte(token))
		res, err := h.db.ExecContext(ctx, `DELETE FROM ageui_ha_session WHERE cluster=$1 AND username=$2 AND digest<>$3 AND expires>now()
 AND ($4='others' OR encode(sha256(digest),'hex')=$4)
 AND EXISTS(SELECT 1 FROM ageui_ha_session WHERE cluster=$1 AND username=$5 AND digest=$3 AND expires>now())`, h.cluster, owner, digest[:], target, actor)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	var count int64
	a.sessions.entries.Range(func(key, value any) bool {
		e := value.(session)
		if key == token || e.username != owner || !time.Now().Before(e.expiresAt) {
			return true
		}
		digest := sha256.Sum256([]byte(key.(string)))
		if target == "others" || target == publicSessionID(digest[:]) {
			// Session tokens never get reused. A concurrent token refresh replaces
			// the entry, so delete by key rather than comparing stale metadata.
			if _, ok := a.sessions.entries.LoadAndDelete(key); ok {
				count++
			}
		}
		return true
	})
	return count, nil
}

func (a *application) serveSessions(w http.ResponseWriter, r *http.Request, actor, token string, admin bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	digest := sha256.Sum256([]byte(token))
	current := publicSessionID(digest[:])
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.ParseForm() != nil || len(r.PostForm["current"]) != 1 || r.PostForm.Get("current") != current || len(r.PostForm["target"]) != 1 {
			writeError(w, 400, "invalid_session", "Некорректный запрос.")
			return
		}
	}
	owner := actor
	if admin {
		params := r.URL.Query()
		if r.Method == http.MethodPost {
			params = r.PostForm
		}
		owner = params.Get("name")
		if len(params["name"]) != 1 || owner == "" || len(owner) > 255 || strings.ContainsAny(owner, "\x00\r\n") {
			writeError(w, 400, "invalid_user", "Укажите логин пользователя.")
			return
		}
	}
	if r.Method == http.MethodPost {
		target := r.PostForm.Get("target")
		if id, err := hex.DecodeString(target); target == current || target != "others" && (err != nil || len(id) != sha256.Size) {
			writeError(w, 400, "invalid_session", "Некорректный сеанс.")
			return
		}
		if admin {
			if aw, ok := w.(*auditWriter); ok {
				aw.entry.Object = owner
				aw.entry.Action = "sessions.end"
				if target == "others" {
					aw.entry.Action = "sessions.others"
					if owner != actor {
						aw.entry.Action = "sessions.all"
					}
				}
			}
			if !a.confirmPermission(w, r, actor, adminSessionsManage) || !a.sessionValid(w, r, token) {
				return
			}
		}
		n, err := a.endSessions(ctx, actor, owner, token, target)
		if err != nil {
			haUnavailable(w)
			return
		}
		if aw, ok := w.(*auditWriter); ok && admin {
			aw.entry.After = strconv.FormatInt(n, 10)
		}
		if n > 0 {
			a.notifyInbox(ctx, owner, inboxItem{Category: "sessions", Severity: "info", Kind: "revoked"})
		}
		a.limits.securityLog(r).InfoContext(ctx, "sessions_revoked", "count", n, "others", target == "others")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	list, err := a.listSessions(ctx, owner, current)
	if err != nil {
		haUnavailable(w)
		return
	}
	if admin {
		writeJSON(w, 200, map[string]any{"current": current, "sessions": list})
		return
	}
	writeJSON(w, 200, list)
}
