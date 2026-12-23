package main

import (
	"context"
	"database/sql"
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

// Years are scoped to the visible job list, independent of the selected date range.
func (a *application) serveHistoryYears(w http.ResponseWriter, r *http.Request, token, owner string, all bool, zone *time.Location) {
	ctx := r.Context()
	var years []int
	var err error
	if ar := a.historyArchive; ar.useIndex("") {
		var snapshot archiveSnapshot
		snapshot, err = ar.snapshotOn(ctx, ar.statsDB(), "")
		if err == nil {
			if all {
				owner = ""
			}
			key := cacheKey("years", snapshot.end, all, owner, zone.String())
			years, err = cachedHistory(ctx, &ar.cache, key, time.Minute, func(work context.Context) ([]int, error) {
				return ar.calendarYears(work, owner, all, snapshot.end, zone)
			})
		}
	} else {
		available := make(map[int]bool)
		err = a.accounting.readSnapshot(ctx, a.accountingFile, a.accountingBytes, "", func(io.ReaderAt) error {
			for user := range a.accounting.owners {
				if !all && user != owner {
					continue
				}
				records := a.accounting.recordsForOwner(user)
				seen := make(map[historyJobKey]bool)
				for i := len(records) - 1; i >= 0; i-- {
					if err := ctx.Err(); err != nil {
						return err
					}
					record := records[i]
					if !seen[record.key] {
						seen[record.key] = true
						available[time.Unix(record.ended, 0).In(zone).Year()] = true
					}
				}
			}
			return nil
		})
		years = slices.Sorted(maps.Keys(available))
	}
	if err != nil {
		a.writeHistoryPage(w, r, token, historyPage{}, err)
		return
	}
	if !historyTimedOut(w, r) && a.sessionValid(w, r, token) {
		if years == nil {
			years = []int{}
		}
		writeJSON(w, http.StatusOK, map[string][]int{"years": years})
	}
}

// Seek to the last job before each local New Year using the history page
// index. Empty years are skipped without scanning or grouping all jobs.
func (a *historyArchive) calendarYears(ctx context.Context, owner string, all bool, end int64, zone *time.Location) (years []int, err error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_years", time.Now(), &err)
	}
	query := "SELECT ended FROM ageui_history_job WHERE cluster=$1 AND version_at<=$2 AND (valid_until IS NULL OR valid_until>$2)"
	args := []any{a.cluster, end}
	if !all {
		query, args = historyCondition(query, args, " AND owner_name=%s", owner)
	}
	var before int64
	for {
		stmt, params := query, args
		if len(years) > 0 {
			stmt, params = historyCondition(query, args, " AND ended<%s", before)
		}
		var ended int64
		err = a.statsDB().QueryRowContext(ctx, stmt+" ORDER BY ended DESC LIMIT 1", params...).Scan(&ended)
		if err == sql.ErrNoRows {
			break
		}
		if err != nil {
			return nil, err
		}
		year := time.Unix(ended, 0).In(zone).Year()
		years = append(years, year)
		before = time.Date(year, 1, 1, 0, 0, 0, 0, zone).Unix()
	}
	slices.Reverse(years)
	return years, nil
}
