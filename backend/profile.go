package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"
)

func profileLocation(name string) (*time.Location, error) {
	if name == "" {
		return time.UTC, nil
	}
	if len(name) > 100 || (name != "UTC" && !strings.Contains(name, "/")) || strings.ContainsAny(name, "\\:") {
		return nil, errors.New("invalid timezone")
	}
	return time.LoadLocation(name)
}

func (a *application) serveProfile(w http.ResponseWriter, r *http.Request, owner, token string) {
	profile := struct {
		AdminQueueSlots     bool `json:"adminQueueSlots,omitempty"`
		AdminQueueClear     bool `json:"adminQueueClear,omitempty"`
		AdminQueueExecution bool `json:"adminQueueExecution,omitempty"`
		AdminBatch          bool `json:"adminBatch,omitempty"`
		AdminQueueActions   bool `json:"adminQueueActions,omitempty"`
		AdminJobBatch       bool `json:"adminJobBatch,omitempty"`
		AdminJobCancel      bool `json:"adminJobCancel,omitempty"`
		AdminDrain          bool `json:"adminDrain,omitempty"`
		QueueConfigEdit     bool `json:"queueConfigEdit,omitempty"`
		QueueState          bool `json:"queueState,omitempty"`
		QueueConfig         bool `json:"queueConfig,omitempty"`
		AdminActions        bool `json:"adminActions,omitempty"`
		permissionSummary
		AllowClusterHistory bool                         `json:"allowClusterHistory"`
		AllowClusterJobs    bool                         `json:"allowClusterJobs,omitempty"`
		ProfileEmail        string                       `json:"profileEmail,omitempty"`
		InboxNotifications  *jobNotifications            `json:"inboxNotifications,omitempty"`
		Notifications       *jobNotifications            `json:"notifications,omitempty"`
		Email               *emailAddress                `json:"email,omitempty"`
		Method              string                       `json:"authMethod,omitempty"`
		Provider            string                       `json:"authProvider,omitempty"`
		LogoutMode          string                       `json:"logoutMode,omitempty"`
		FilterSets          *map[string]filterCollection `json:"filterSets,omitempty"`
		Cluster             string                       `json:"cluster"`
		Favorites           *favorites                   `json:"favorites,omitempty"`
		User                string                       `json:"user"`
		Zone                string                       `json:"timezone"`
		Layout              *profileLayout               `json:"layout,omitempty"`
		StartTab            string                       `json:"startTab"`
		Compact             bool                         `json:"compact"`
		Persistent          bool                         `json:"persistent"`
		Announcements       bool                         `json:"announcements"`
	}{
		StartTab: "last", Cluster: a.clusterID, User: owner, Persistent: a.shares != nil, Announcements: a.shares != nil,
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 104<<10)
		if r.ParseForm() != nil || r.PostForm.Get("user") != owner {
			writeError(w, 400, "invalid_profile", "Некорректный профиль.")
			return
		}
		if r.PostForm.Has("inboxNotifications") {
			a.saveInboxPreferences(w, r, owner)
			return
		}
		if r.PostForm.Has("notifications") {
			a.saveNotifications(w, r, owner, token)
			return
		}
		if r.PostForm.Has("layout") {
			a.saveLayout(w, r, owner)
			return
		}
		if r.PostForm.Has("startTab") {
			tab := r.PostForm.Get("startTab")
			if len(r.PostForm) != 2 || len(r.PostForm["user"]) != 1 || len(r.PostForm["startTab"]) != 1 || !validStartTab(tab) {
				writeError(w, 400, "invalid_profile", "Некорректная стартовая вкладка.")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if _, err := a.shares.profileStartTab(ctx, owner, tab); err != nil {
				writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.PostForm.Has("compact") {
			value := r.PostForm.Get("compact")
			if len(r.PostForm) != 2 || len(r.PostForm["compact"]) != 1 || (value != "0" && value != "1") {
				writeError(w, 400, "invalid_profile", "Некорректный режим отображения.")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			compact := value == "1"
			if a.shares == nil {
				writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
				return
			}
			if _, err := a.shares.profileDensity(ctx, owner, &compact); err != nil {
				writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.PostForm.Has("filters") {
			a.saveFilterSets(w, r, owner)
			return
		}
		if r.PostForm.Has("favorite") {
			a.saveFavorite(w, r, owner)
			return
		}
		if len(r.PostForm["timezone"]) != 1 {
			writeError(w, 400, "invalid_profile", "Некорректный профиль.")
			return
		}
		profile.Zone = r.PostForm.Get("timezone")
		if _, err := profileLocation(profile.Zone); err != nil {
			writeError(w, 400, "invalid_timezone", "Неизвестный часовой пояс.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	summary, err := a.permissionSummary(ctx, owner)
	if err == errPermissionCache {
		writeError(w, 503, "permissions_unavailable", "Не удалось проверить права доступа.")
		return
	}
	if err != nil {
		writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
		return
	}
	profile.permissionSummary = summary
	profile.AdminActions = a.admin != nil && summary.Permissions[adminOpen] && summary.Permissions[nodesRead] && summary.Permissions[queuesRead] && gridMask(summary.Role) != 0
	profile.QueueConfigEdit = profile.AdminActions && a.admin.queueChanges && gridMask(summary.Role) == managerMask && summary.Permissions[queuesConfigure]
	profile.QueueState = profile.AdminActions && a.admin.queueChanges && summary.Permissions[queuesManage]
	profile.QueueConfig = profile.AdminActions
	profile.AdminQueueActions = profile.AdminActions && a.admin.queueChanges && summary.Permissions[nodesManage]
	profile.AdminQueueSlots = profile.AdminQueueActions && gridMask(summary.Role) == managerMask
	profile.AdminQueueClear = profile.AdminQueueActions
	profile.AdminQueueExecution = profile.AdminQueueActions
	profile.AdminBatch = profile.AdminQueueActions && a.shares != nil && a.auditDays > 0
	profile.AdminJobCancel = profile.AdminActions && summary.Permissions[jobsManageAll] && a.shares != nil
	profile.AdminJobBatch = profile.AdminJobCancel && a.auditDays > 0
	profile.AdminDrain = profile.AdminQueueActions && a.shares != nil
	profile.AllowClusterJobs = summary.Permissions[jobsReadAll]
	profile.AllowClusterHistory = summary.Permissions[historyReadAll]
	if s := a.shares; s != nil {
		zone, err := s.profileZone(ctx, owner, profile.Zone, r.Method == http.MethodPost)
		profile.Zone = zone
		if err != nil {
			writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
			return
		}
		if r.Method == http.MethodGet {
			if tab, err := s.profileStartTab(ctx, owner, ""); err == nil && validStartTab(tab) {
				profile.StartTab = tab
			}
			profile.Layout = s.loadLayout(ctx, owner)
			profile.Compact, _ = s.profileDensity(ctx, owner, nil)
			if sets, err := s.filterSets(ctx, owner); err == nil {
				profile.FilterSets = &sets
			}
			// A missing grant for favorites must not disable time zone preferences.
			if saved, err := s.favorites(ctx, owner); err == nil {
				profile.Favorites = saved
			}
		}
	}
	if r.Method == http.MethodGet && a.shares != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if n, err := a.shares.inboxPreferences(ctx, owner); err == nil {
			n.restrict(summary.Permissions)
			profile.InboxNotifications = &n
		}
	}
	if r.Method == http.MethodGet || a.mailer != nil {
		email, address, err := a.sessionEmail(r.Context(), token)
		if err != nil {
			haUnavailable(w)
			return
		}
		profile.ProfileEmail = address
		if a.mailer != nil {
			profile.Email = &email
		}
		if a.mailer != nil && a.shares != nil && r.Method == http.MethodGet {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if subs, err := a.shares.subscriptions(ctx, owner); err == nil {
				n := subs[owner].jobNotifications
				n.restrict(summary.Permissions)
				profile.Notifications = &n
			}
		}
	}
	if strings.HasPrefix(token, "ldap.") {
		profile.Method = "ldap"
	} else if strings.HasPrefix(token, "oidc.") {
		profile.Method = "oidc"
		if a.sso != nil {
			profile.Provider = a.sso.cfg.name
			if a.sso.logoutURL(r.Context()) != "" {
				profile.LogoutMode = a.sso.cfg.logoutMode
			}
		}
	}
	writeJSON(w, http.StatusOK, profile)
}

// Reuse the writable application database even when metric collection is off.
func (s *jobShareStore) profileZone(ctx context.Context, owner, zone string, save bool) (string, error) {
	run := func() (string, error) {
		if save {
			_, err := s.db.ExecContext(ctx, `INSERT INTO ageui_profiles (cluster_id,owner,timezone) VALUES ($1,$2,$3)
 ON CONFLICT(cluster_id,owner) DO UPDATE SET timezone=excluded.timezone`, s.cluster, owner, zone)
			return zone, err
		}
		var stored string
		err := s.db.QueryRowContext(ctx, "SELECT timezone FROM ageui_profiles WHERE cluster_id=$1 AND owner=$2", s.cluster, owner).Scan(&stored)
		if err == sql.ErrNoRows {
			return "", nil
		}
		return stored, err
	}
	// Existing deployments may grant only data privileges to API replicas.
	if result, err := run(); err == nil {
		return result, nil
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_profiles (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, timezone TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner))`); err != nil {
		return "", err
	}
	return run()
}

// Keep existing time zone profiles usable without an ALTER TABLE grant.
func (s *jobShareStore) profileDensity(ctx context.Context, owner string, save *bool) (bool, error) {
	run := func() (bool, error) {
		if save != nil {
			_, err := s.db.ExecContext(ctx, `INSERT INTO ageui_density (cluster_id,owner,compact) VALUES ($1,$2,$3)
 ON CONFLICT(cluster_id,owner) DO UPDATE SET compact=excluded.compact`, s.cluster, owner, *save)
			return *save, err
		}
		var compact bool
		err := s.db.QueryRowContext(ctx, "SELECT compact FROM ageui_density WHERE cluster_id=$1 AND owner=$2", s.cluster, owner).Scan(&compact)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return compact, err
	}
	if result, err := run(); err == nil {
		return result, nil
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_density (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, compact BOOLEAN NOT NULL,
 PRIMARY KEY(cluster_id,owner))`); err != nil {
		return false, err
	}
	return run()
}

func validStartTab(tab string) bool {
	switch tab {
	case "last", "overview", "jobs", "queues", "nodes", "events", "reports":
		return true
	}
	return false
}

// An empty value reads the preference. "last" explicitly restores session navigation.
func (s *jobShareStore) profileStartTab(ctx context.Context, owner, value string) (string, error) {
	if s == nil {
		return "", errors.New("profile storage unavailable")
	}
	run := func() (string, error) {
		if value != "" {
			_, err := s.db.ExecContext(ctx, `INSERT INTO ageui_start_tabs (cluster_id,owner,tab) VALUES ($1,$2,$3)
 ON CONFLICT(cluster_id,owner) DO UPDATE SET tab=excluded.tab`, s.cluster, owner, value)
			return value, err
		}
		var tab string
		err := s.db.QueryRowContext(ctx, "SELECT tab FROM ageui_start_tabs WHERE cluster_id=$1 AND owner=$2", s.cluster, owner).Scan(&tab)
		if err == sql.ErrNoRows {
			return "last", nil
		}
		return tab, err
	}
	if result, err := run(); err == nil {
		return result, nil
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_start_tabs (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, tab TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner))`); err != nil {
		return "", err
	}
	return run()
}
