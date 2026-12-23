package main

import (
	"context"
	"time"
)

// Use the same latest job records and snapshot as the history counters.
type historyTimeline map[string]historyOutcomes

func (f historyFilters) timelineLayout() string {
	if f.from > 0 && f.until > f.from {
		if f.until-f.from <= 25*3600 {
			return "2006-01-02 15:00 -0700"
		}
		if f.until-f.from <= 100*86400 {
			return time.DateOnly
		}
	}
	return "2006-01"
}

func (f historyFilters) newTimeline() historyTimeline {
	points := historyTimeline{}
	if f.from == 0 || f.until == 0 {
		return points
	}
	layout := f.timelineLayout()
	start := time.Unix(f.from, 0).In(f.timelineZone)
	y, m, d := start.Date()
	if layout == "2006-01" {
		d = 1
	}
	at := time.Date(y, m, d, 0, 0, 0, 0, f.timelineZone)
	// Bound empty buckets even for arbitrary API ranges.
	for i := 0; i < 240 && at.Unix() < f.until; i++ {
		if at.Unix() >= f.from || layout == "2006-01" {
			points[at.Format(layout)] = historyOutcomes{}
		}
		switch layout {
		case "2006-01":
			at = at.AddDate(0, 1, 0)
		case time.DateOnly:
			at = at.AddDate(0, 0, 1)
		default:
			at = at.Add(time.Hour)
		}
	}
	return points
}

func (points historyTimeline) add(f historyFilters, ended, count, failed int64) {
	key := time.Unix(ended, 0).In(f.timelineZone).Format(f.timelineLayout())
	point := points[key]
	point.Successful += count - failed
	point.Failed += failed
	points[key] = point
}

func (a *historyArchive) timeline(ctx context.Context, db historyStatsReader, f historyFilters, where string, args []any) (historyTimeline, error) {
	// Both databases support integer division. Quarter-hour buckets preserve
	// modern timezone offsets without relying on the database server's zone.
	rows, err := db.QueryContext(ctx, "SELECT ended/900, COUNT(*), COUNT(*) FILTER (WHERE failed)"+where+" GROUP BY 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := f.newTimeline()
	for rows.Next() {
		var bucket, count, failed int64
		if err := rows.Scan(&bucket, &count, &failed); err != nil {
			return nil, err
		}
		points.add(f, bucket*900, count, failed)
	}
	return points, rows.Err()
}
