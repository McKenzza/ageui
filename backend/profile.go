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

func (a *application) serveProfile(w http.ResponseWriter, r *http.Request, owner string) {
	profile := struct {
		FilterSets *map[string]filterCollection `json:"filterSets,omitempty"`
		Cluster    string                       `json:"cluster"`
		Favorites  *favorites                   `json:"favorites,omitempty"`
		User       string                       `json:"user"`
		Zone       string                       `json:"timezone"`
		Persistent bool                         `json:"persistent"`
	}{Cluster: a.clusterID, User: owner, Persistent: a.shares != nil}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 104<<10)
		if r.ParseForm() != nil || r.PostForm.Get("user") != owner {
			writeError(w, 400, "invalid_profile", "Некорректный профиль.")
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
	if s := a.shares; s != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		zone, err := s.profileZone(ctx, owner, profile.Zone, r.Method == http.MethodPost)
		profile.Zone = zone
		if err != nil {
			writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
			return
		}
		if r.Method == http.MethodGet {
			if sets, err := s.filterSets(ctx, owner); err == nil {
				profile.FilterSets = &sets
			}
			// A missing grant for favorites must not disable time zone preferences.
			if saved, err := s.favorites(ctx, owner); err == nil {
				profile.Favorites = saved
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
