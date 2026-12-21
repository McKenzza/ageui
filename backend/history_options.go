package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// Options are independent of pagination and of the other selected values.
func (a *application) serveHistoryOptions(w http.ResponseWriter, r *http.Request, token, owner, cursor string, f historyFilters) {
	queues, nodes, owners := map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(user, queue, node string) {
		if f.cluster {
			owners[user] = true
		}
		if queue != "" {
			queues[strings.ToLower(queue)] = true
		}
		if node != "" {
			nodes[strings.ToLower(node)] = true
		}
	}
	ctx := r.Context()
	var err error
	if a.historyArchive.useIndex(cursor) {
		err = a.historyArchive.filterOptions(ctx, owner, f, add)
	} else {
		err = a.accounting.readSnapshot(ctx, a.accountingFile, a.accountingBytes, cursor, func(io.ReaderAt) error {
			for user, history := range a.accounting.owners {
				if !f.cluster && user != owner {
					continue
				}
				for location := range history.locations {
					add(user, location.queue, location.node)
				}
			}
			return nil
		})
	}
	if err != nil {
		a.writeHistoryPage(w, r, token, historyPage{}, err)
		return
	}
	if !historyTimedOut(w, r) && a.sessionValid(w, r, token) {
		writeJSON(w, http.StatusOK, map[string][]string{"queue": slices.Sorted(maps.Keys(queues)), "node": slices.Sorted(maps.Keys(nodes)), "owner": slices.Sorted(maps.Keys(owners))})
	}
}

func (a *historyArchive) filterOptions(ctx context.Context, owner string, f historyFilters, add func(string, string, string)) error {
	if a == nil {
		return errHistoryCursor
	}
	where := " FROM ageui_history_job WHERE cluster=$1 AND valid_until IS NULL"
	args := []any{a.cluster}
	if !f.cluster {
		where, args = historyCondition(where, args, " AND owner_name=%s", owner)
	}
	where, args = applyHistoryFilters(where, args, historyFilters{from: f.from, until: f.until})
	rows, err := a.db.QueryContext(ctx, "SELECT DISTINCT owner_name,queue_search,node_search"+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var user, queue, node string
		if err := rows.Scan(&user, &queue, &node); err != nil {
			return err
		}
		add(user, queue, node)
	}
	return rows.Err()
}
