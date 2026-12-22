package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const inboxGroupsSchema = `CREATE TABLE IF NOT EXISTS ageui_inbox_groups (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, group_key TEXT NOT NULL,
 item_id BIGINT NOT NULL, opened BIGINT NOT NULL, PRIMARY KEY(cluster_id,owner,group_key))`

// A single item keeps the original response shape. Expanded groups contain
// plain items, never nested groups. Keep the payload bounded for large arrays.
type inboxGroup struct {
	Members []inboxItem `json:"members"`
	Count   int         `json:"count"`
}

func (s *jobShareStore) readGroup(ctx context.Context, tx *sql.Tx, owner string, id int64) (inboxGroup, error) {
	var item inboxItem
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT category,severity,kind,job_id,submitted,created,details FROM ageui_inbox WHERE cluster_id=$1 AND owner=$2 AND id=$3`, s.cluster, owner, id).Scan(&item.Category, &item.Severity, &item.Kind, &item.Job, &item.Submitted, &item.Created, &raw)
	var group inboxGroup
	if err != nil {
		return group, err
	}
	if err = json.Unmarshal([]byte(raw), &group); err != nil {
		return group, err
	}
	if group.Count == 0 {
		item.Details = json.RawMessage(raw)
		group = inboxGroup{[]inboxItem{item}, 1}
	}
	return group, nil
}

func (s *jobShareStore) writeGroup(ctx context.Context, tx *sql.Tx, owner string, id int64, g inboxGroup, alert bool, updated int64) (int64, error) {
	head := g.Members[0]
	if len(g.Members) > 1 {
		// Keep the most severe open incident visible until all members recover.
		rank := map[string]int{"error": 3, "warning": 2, "info": 1}
		for _, item := range g.Members[1:] {
			if rank[item.Severity] > rank[head.Severity] {
				head = item
			}
		}
		data, err := json.Marshal(g)
		if err != nil {
			return 0, err
		}
		head.Details = data
	}
	if id == 0 {
		err := tx.QueryRowContext(ctx, `INSERT INTO ageui_inbox(cluster_id,owner,category,severity,kind,job_id,submitted,created,details)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, s.cluster, owner, head.Category, head.Severity, head.Kind, head.Job, head.Submitted, head.Created, string(head.Details)).Scan(&id)
		return id, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE ageui_inbox SET updated=$8,kind=$1,severity=$2,details=$3,is_read=CASE WHEN $4 THEN FALSE ELSE is_read END WHERE cluster_id=$5 AND owner=$6 AND id=$7`, head.Kind, head.Severity, string(head.Details), alert, s.cluster, owner, id, updated)
	return id, err
}

func (s *jobShareStore) appendGroup(ctx context.Context, tx *sql.Tx, owner, key string, items []inboxItem, linked bool, stats *noticeStats) (int64, error) {
	now := items[0].Created
	var id int64
	var g inboxGroup
	err := tx.QueryRowContext(ctx, `SELECT item_id FROM ageui_inbox_groups WHERE cluster_id=$1 AND owner=$2 AND group_key=$3 AND opened>$4`, s.cluster, owner, key, now-aggregationSeconds).Scan(&id)
	if err == nil {
		g, err = s.readGroup(ctx, tx, owner, id)
	}
	if errors.Is(err, sql.ErrNoRows) || linked && g.Count >= maxNotices {
		g = inboxGroup{}
		id = 0
	} else if err != nil {
		return 0, err
	}
	stats.aggregated += len(items)
	if id == 0 {
		stats.created++
		stats.aggregated--
	}
	g.Count += len(items)
	g.Members = append(g.Members, items[:min(maxNotices-len(g.Members), len(items))]...)
	newID, err := s.writeGroup(ctx, tx, owner, id, g, true, now)
	if err != nil || id != 0 {
		return newID, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ageui_inbox_groups(cluster_id,owner,group_key,item_id,opened) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(cluster_id,owner,group_key) DO UPDATE SET item_id=excluded.item_id,opened=excluded.opened`, s.cluster, owner, key, newID, now)
	return newID, err
}

func (s *jobShareStore) groupJobs(ctx context.Context, tx *sql.Tx, owner string, items []inboxItem, now int64, stats *noticeStats) error {
	groups := map[string][]inboxItem{}
	var keys []string
	for _, item := range items {
		var detail struct{ Tasks string }
		if err := json.Unmarshal(item.Details, &detail); err != nil {
			return err
		}
		key := "job/" + item.Kind
		if detail.Tasks != "" {
			key += fmt.Sprintf("/%d/%d", item.Job, item.Submitted)
		} else if item.Severity == "error" {
			stats.created++
			if err := s.insertInbox(ctx, tx, owner, item, now); err != nil {
				return err
			}
			continue
		}
		item.Created = now
		if len(groups[key]) == 0 {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], item)
	}
	for _, key := range keys {
		if _, err := s.appendGroup(ctx, tx, owner, key, groups[key], false, stats); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM ageui_inbox_groups WHERE cluster_id=$1 AND owner=$2 AND opened<=$3", s.cluster, owner, now-aggregationSeconds)
	return err
}
