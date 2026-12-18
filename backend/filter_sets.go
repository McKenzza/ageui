package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type filterSet struct {
	Name    string              `json:"name"`
	Default bool                `json:"default,omitempty"`
	Values  map[string][]string `json:"values"`
}

type filterCollection struct {
	Revision int64       `json:"revision"`
	Items    []filterSet `json:"items"`
}

func validFilterSets(scope, data string) ([]filterSet, bool) {
	switch scope {
	case "jobs", "history", "queues", "nodes", "events", "reports":
	default:
		return nil, false
	}
	var items []filterSet
	if len(data) > 32<<10 || !utf8.ValidString(data) || json.Unmarshal([]byte(data), &items) != nil || items == nil || len(items) > 30 {
		return nil, false
	}
	names := map[string]bool{}
	hasDefault := false
	for _, item := range items {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if name == "" || strings.IndexFunc(item.Name, unicode.IsControl) >= 0 || utf8.RuneCountInString(item.Name) > 64 || names[name] || (item.Default && hasDefault) || len(item.Values) == 0 || len(item.Values) > 24 {
			return nil, false
		}
		names[name] = true
		hasDefault = hasDefault || item.Default
		for key, values := range item.Values {
			if len(key) > 64 || values == nil || len(values) > 2048 {
				return nil, false
			}
			for _, v := range values {
				if len(v) > 1024 || strings.ContainsRune(v, 0) {
					return nil, false
				}
			}
		}
	}
	return items, true
}

func (s *jobShareStore) ensureFilterSets(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_filter_sets (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, scope TEXT NOT NULL, revision BIGINT NOT NULL, items TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner,scope))`)
	return err
}

func (s *jobShareStore) filterSets(ctx context.Context, owner string) (map[string]filterCollection, error) {
	const query = "SELECT scope,revision,items FROM ageui_filter_sets WHERE cluster_id=$1 AND owner=$2"
	rows, err := s.db.QueryContext(ctx, query, s.cluster, owner)
	if err != nil {
		if err = s.ensureFilterSets(ctx); err != nil {
			return nil, err
		}
		rows, err = s.db.QueryContext(ctx, query, s.cluster, owner)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	result := map[string]filterCollection{}
	for rows.Next() {
		var scope, data string
		var collection filterCollection
		if err := rows.Scan(&scope, &collection.Revision, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &collection.Items); err != nil {
			return nil, err
		}
		result[scope] = collection
	}
	return result, rows.Err()
}

func (a *application) saveFilterSets(w http.ResponseWriter, r *http.Request, owner string) {
	form := r.PostForm
	scope := form.Get("scope")
	items, ok := validFilterSets(scope, form.Get("filters"))
	rev, err := strconv.ParseInt(form.Get("revision"), 10, 64)
	if !ok || err != nil || rev < 0 || form.Has("favorite") || form.Has("timezone") {
		writeError(w, 400, "invalid_filters", "Некорректный набор фильтров.")
		return
	}
	s := a.shares
	if s == nil {
		writeError(w, 503, "profile_unavailable", "Хранилище профиля отключено.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	// Compare revisions atomically so another tab cannot silently overwrite a collection.
	data, _ := json.Marshal(items)
	query := `UPDATE ageui_filter_sets SET items=$4,revision=revision+1 WHERE cluster_id=$1 AND owner=$2 AND scope=$3 AND revision=$5`
	args := []any{s.cluster, owner, scope, string(data)}
	if rev == 0 {
		query = `INSERT INTO ageui_filter_sets (cluster_id,owner,scope,items,revision) VALUES ($1,$2,$3,$4,1) ON CONFLICT(cluster_id,owner,scope) DO NOTHING`
	} else {
		args = append(args, rev)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil && s.ensureFilterSets(ctx) == nil {
		result, err = s.db.ExecContext(ctx, query, args...)
	}
	var changed int64
	if err == nil {
		changed, err = result.RowsAffected()
	}
	if err != nil {
		writeError(w, 503, "profile_unavailable", "Настройки профиля недоступны.")
		return
	}
	if changed == 0 {
		writeError(w, 409, "filters_changed", "Наборы фильтров уже изменены.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
