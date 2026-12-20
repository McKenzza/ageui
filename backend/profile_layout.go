package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

type profileLayout struct {
	Overview []string `json:"overview"`
	Mobile   []string `json:"mobile"`
}

func validSelection(values []string, limit int, allowed ...string) bool {
	if len(values) == 0 || len(values) > limit {
		return false
	}
	for i, value := range values {
		if !slices.Contains(allowed, value) || slices.Contains(values[:i], value) {
			return false
		}
	}
	return true
}

func (l profileLayout) valid() bool {
	return validSelection(l.Overview, 6, "summary", "load", "jobs", "queues", "problems", "recent") &&
		validSelection(l.Mobile, 4, "overview", "jobs", "queues", "nodes", "events", "reports")
}

func (a *application) saveLayout(w http.ResponseWriter, r *http.Request, owner string) {
	var layout profileLayout
	form := r.PostForm
	if len(form) != 2 || len(form["user"]) != 1 || len(form["layout"]) != 1 || json.Unmarshal([]byte(form.Get("layout")), &layout) != nil || !layout.valid() {
		writeError(w, 400, "invalid_profile", "Некорректный состав обзора или меню.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if a.shares == nil || a.shares.storeLayout(ctx, owner, layout) != nil {
		writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const layoutSchema = `CREATE TABLE IF NOT EXISTS ageui_layouts (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, preferences TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner))`

func (s *jobShareStore) storeLayout(ctx context.Context, owner string, layout profileLayout) error {
	data, err := json.Marshal(layout)
	if err != nil {
		return err
	}
	const query = `INSERT INTO ageui_layouts (cluster_id,owner,preferences) VALUES ($1,$2,$3)
 ON CONFLICT(cluster_id,owner) DO UPDATE SET preferences=excluded.preferences`
	if _, err = s.db.ExecContext(ctx, query, s.cluster, owner, string(data)); err == nil {
		return nil
	}
	if _, err = s.db.ExecContext(ctx, layoutSchema); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, query, s.cluster, owner, string(data))
	return err
}

func (s *jobShareStore) loadLayout(ctx context.Context, owner string) *profileLayout {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT preferences FROM ageui_layouts WHERE cluster_id=$1 AND owner=$2", s.cluster, owner).Scan(&data)
	if err != nil {
		if err != sql.ErrNoRows {
			_, _ = s.db.ExecContext(ctx, layoutSchema)
		}
		return nil
	}
	var layout profileLayout
	if json.Unmarshal([]byte(data), &layout) != nil || !layout.valid() {
		return nil
	}
	return &layout
}
