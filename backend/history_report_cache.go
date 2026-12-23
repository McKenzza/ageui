package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// A closed month stays reusable as the current accounting file grows.
// Only use month revisions for reports independent of later execution filters.
// Check readiness, pending hours and the revision in one PostgreSQL snapshot.
func (a *historyArchive) reportVersion(ctx context.Context, f historyFilters, closed bool) (int64, bool, error) {
	if !a.postgres {
		snap, err := a.snapshot(ctx, "")
		return snap.end, false, err
	}
	// A local month may overlap two different UTC months.
	start := time.Unix(f.from, 0).UTC()
	firstMonth := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	var version int64
	var published bool
	err := a.db.QueryRowContext(ctx, `WITH state AS (
 SELECT c.committed,COALESCE(s.seeded AND s.tracked=c.committed,false)
 AND NOT EXISTS (SELECT 1 FROM ageui_history_pending p WHERE p.cluster=$1
 AND p.hour_start+3600>$2 AND p.hour_start<$3) AS published
 FROM ageui_history_checkpoint c LEFT JOIN ageui_history_rollup_state s USING(cluster)
 WHERE c.cluster=$1 AND c.ready)
 SELECT CASE WHEN published AND $4::boolean THEN
 (SELECT COALESCE(SUM(revision),0)::bigint FROM ageui_history_month_revision
 WHERE cluster=$1 AND month_start>=$5 AND month_start<$3)
 ELSE committed END,published FROM state`, a.cluster, f.from, f.until, closed, firstMonth.Unix()).Scan(&version, &published)
	return version, published, err
}

func (a *historyArchive) cachedReport(ctx context.Context, owner, group string, f historyFilters, analytics bool, loc *time.Location) (json.RawMessage, error) {
	from, until := time.Unix(f.from, 0).In(loc), time.Unix(f.until, 0).In(loc)
	closed := group == "month" && from.Day() == 1 && until.Day() == 1 && !until.After(time.Now()) &&
		!analytics && f.query == "" && f.result == "" && f.node == "" && len(f.nodes) == 0
	version, published, err := a.reportVersion(ctx, f, closed)
	uncached := errors.Is(err, errHistoryCursor) || errors.Is(err, sql.ErrNoRows)
	if err != nil && !uncached {
		return nil, err
	}
	kind, ttl := "report", 10*time.Minute
	if closed && published {
		kind, ttl = "closed_month", 24*time.Hour
	}
	load := func(work context.Context) (any, error) {
		if group == "" {
			return a.report(work, owner, f.from, f.until)
		}
		var analysis *reportAnalysis
		if analytics {
			analysis = &reportAnalysis{first: make(map[attemptKey]firstAttempt)}
		}
		rows, err := a.periodReport(work, owner, f, group, analysis, loc)
		if analysis != nil && err == nil {
			analysis.Totals.finish()
			return map[string]any{"rows": rows, "totals": analysis.Totals}, nil
		}
		return rows, err
	}
	if uncached {
		return encodeHistory(ctx, load)
	}
	key := cacheKey(kind, owner, group, f, analytics, loc.String(), version, published)
	return a.cache.get(ctx, key, ttl, load)
}
