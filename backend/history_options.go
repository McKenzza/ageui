package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Options are independent of pagination and of the other selected values.
func (a *application) serveHistoryOptions(w http.ResponseWriter, r *http.Request, token, owner, cursor string, f historyFilters) {
	ctx := r.Context()
	var options map[string][]string
	var err error
	if a.historyArchive.useIndex(cursor) {
		ar := a.historyArchive
		if ar == nil {
			err = errHistoryCursor
		} else {
			var snapshot archiveSnapshot
			snapshot, err = ar.snapshotOn(ctx, ar.statsDB(), cursor)
			if err == nil {
				scope := owner
				if f.cluster {
					scope = ""
				}
				key := cacheKey("options", snapshot.end, f.cluster, scope, f.from, f.until)
				options, err = cachedHistory(ctx, &ar.cache, key, 5*time.Minute, func(work context.Context) (map[string][]string, error) {
					return historyOptions(f.cluster, func(add func(string, string, string)) error {
						return ar.filterOptions(work, owner, f, snapshot.end, add)
					})
				})
			}
		}
	} else {
		options, err = historyOptions(f.cluster, func(add func(string, string, string)) error {
			return a.accounting.readSnapshot(ctx, a.accountingFile, a.accountingBytes, cursor, func(io.ReaderAt) error {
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
		})
	}
	if err != nil {
		a.writeHistoryPage(w, r, token, historyPage{}, err)
		return
	}
	if !historyTimedOut(w, r) && a.sessionValid(w, r, token) {
		writeJSON(w, http.StatusOK, options)
	}
}

func historyOptions(cluster bool, read func(func(string, string, string)) error) (map[string][]string, error) {
	queues, nodes, owners := map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(user, queue, node string) {
		if cluster {
			owners[user] = true
		}
		if queue != "" {
			queues[strings.ToLower(queue)] = true
		}
		if node != "" {
			nodes[strings.ToLower(node)] = true
		}
	}

	if err := read(add); err != nil {
		return nil, err
	}
	return map[string][]string{"queue": slices.Sorted(maps.Keys(queues)), "node": slices.Sorted(maps.Keys(nodes)), "owner": slices.Sorted(maps.Keys(owners))}, nil
}

func (a *historyArchive) filterOptions(ctx context.Context, owner string, f historyFilters, end int64, add func(string, string, string)) (opErr error) {
	if a == nil {
		return errHistoryCursor
	}
	if a.monitor != nil {
		defer a.monitor.observeDB("history_options", time.Now(), &opErr)
	}
	where := " FROM ageui_history_job WHERE cluster=$1 AND version_at<=$2 AND (valid_until IS NULL OR valid_until>$2)"
	args := []any{a.cluster, end}
	if !f.cluster {
		where, args = historyCondition(where, args, " AND owner_name=%s", owner)
	}
	where, args = applyHistoryFilters(where, args, historyFilters{from: f.from, until: f.until})
	rows, err := a.statsDB().QueryContext(ctx, "SELECT DISTINCT owner_name,queue_search,node_search"+where, args...)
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
