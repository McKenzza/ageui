package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
)

type favorites struct {
	Nodes  []string `json:"node"`
	Queues []string `json:"queue"`
}

func (s *jobShareStore) ensureFavorites(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_favorites (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner,kind,name))`)
	return err
}

func (s *jobShareStore) favorites(ctx context.Context, owner string) (*favorites, error) {
	const query = "SELECT kind,name FROM ageui_favorites WHERE cluster_id=$1 AND owner=$2"
	rows, err := s.db.QueryContext(ctx, query, s.cluster, owner)
	if err != nil {
		if err = s.ensureFavorites(ctx); err != nil {
			return nil, err
		}
		rows, err = s.db.QueryContext(ctx, query, s.cluster, owner)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	result := &favorites{Nodes: []string{}, Queues: []string{}}
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			return nil, err
		}
		switch kind {
		case "node":
			result.Nodes = append(result.Nodes, name)
		case "queue":
			result.Queues = append(result.Queues, name)
		}
	}
	return result, rows.Err()
}

// Match the objects available in the catalog and live snapshots. Removing
// a favorite must still work after an object disappears from the cluster.
func (a *application) knownFavorite(kind, name string) bool {
	if kind == "node" {
		return slices.Contains(a.nodes, name) || slices.ContainsFunc(a.nodeStatus.current(a.nodes).Nodes, func(n nodeStatus) bool { return n.Name == name })
	}
	if slices.Contains(a.queues, name) {
		return true
	}
	if _, ok := a.queueUsage.snapshot().slots[name]; ok {
		return true
	}
	if a.jobs != nil {
		if _, ok := a.jobs.queueStats()[name]; ok {
			return true
		}
	}
	for _, n := range a.nodeStatus.current(nil).Nodes {
		for _, q := range n.Queues {
			if queue, _, _ := strings.Cut(q.Name, "@"); queue == name {
				return true
			}
		}
	}
	return false
}

func (a *application) saveFavorite(w http.ResponseWriter, r *http.Request, owner string) {
	kind, name, value := r.PostForm.Get("kind"), r.PostForm.Get("name"), r.PostForm.Get("favorite")
	if (kind != "node" && kind != "queue") || name == "" || len(name) > 255 || (value != "1" && value != "0") || r.PostForm.Has("timezone") || (value == "1" && !a.knownFavorite(kind, name)) {
		writeError(w, 400, "invalid_favorite", "Некорректный узел или очередь.")
		return
	}
	s := a.shares
	if s == nil {
		writeError(w, 503, "profile_unavailable", "Хранилище профиля отключено.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	query := "DELETE FROM ageui_favorites WHERE cluster_id=$1 AND owner=$2 AND kind=$3 AND name=$4"
	if value == "1" {
		query = "INSERT INTO ageui_favorites (cluster_id,owner,kind,name) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING"
	}
	write := func() error {
		_, err := s.db.ExecContext(ctx, query, s.cluster, owner, kind, name)
		return err
	}
	if err := write(); err != nil && (s.ensureFavorites(ctx) != nil || write() != nil) {
		writeError(w, 503, "profile_unavailable", "Не удалось сохранить избранное.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
