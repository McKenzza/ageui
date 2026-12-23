package main

import (
	"context"
	"time"
)

type historySummary struct{ Total, Failed int64 }

func (a *historyArchive) summary(ctx context.Context, where string, args []any, owner string, end int64, f historyFilters) (historySummary, error) {
	query := "SELECT COUNT(*)"
	if !f.countOnly {
		query += ", COUNT(*) FILTER (WHERE failed)"
	}
	query += where
	return cachedStats(ctx, a, cacheKey("summary", query, args), time.Minute, func(work context.Context, db historyStatsReader) (historySummary, error) {
		if totals, _, ok, err := a.rollupJobs(work, db, owner, end, f); ok || err != nil {
			return totals, err
		}
		var s historySummary
		dest := []any{&s.Total}
		if !f.countOnly {
			dest = append(dest, &s.Failed)
		}
		err := db.QueryRowContext(work, query, args...).Scan(dest...)
		return s, err
	})
}
