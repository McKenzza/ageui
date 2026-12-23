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
	return cachedHistory(ctx, &a.cache, cacheKey("summary", query, args), time.Minute, func(work context.Context) (result historySummary, opErr error) {
		if a.monitor != nil {
			defer a.monitor.observeDB("history_summary", time.Now(), &opErr)
		}
		if totals, _, ok, err := a.rollupJobs(work, owner, end, f); ok || err != nil {
			return totals, err
		}
		var s historySummary
		dest := []any{&s.Total}
		if !f.countOnly {
			dest = append(dest, &s.Failed)
		}
		err := a.statsDB().QueryRowContext(work, query, args...).Scan(dest...)
		return s, err
	})
}
