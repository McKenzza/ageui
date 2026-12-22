package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"
)

type notificationRetention struct {
	readDays, unreadDays, limit int
	interval                    time.Duration
}

func (c *notificationRetention) register(f *flag.FlagSet) func(map[string]bool) error {
	*c = notificationRetention{30, 90, 1000, time.Hour}
	resolve := registerLimits(f,
		positiveOption{"notifications-read-days", "AGEUI_NOTIFICATIONS_READ_DAYS", "Days to keep read notifications", &c.readDays},
		positiveOption{"notifications-unread-days", "AGEUI_NOTIFICATIONS_UNREAD_DAYS", "Days to keep unread notifications", &c.unreadDays},
		positiveOption{"notifications-max-per-user", "AGEUI_NOTIFICATIONS_MAX_PER_USER", "Maximum inbox entries per user, protecting open incidents", &c.limit})
	f.DurationVar(&c.interval, "notifications-cleanup-interval", c.interval, "Time between notification cleanup runs")
	return func(explicit map[string]bool) error {
		if err := resolve(explicit); err != nil {
			return err
		}
		if c.readDays > 36500 || c.unreadDays > 36500 {
			return fmt.Errorf("notification retention cannot exceed 36500 days")
		}
		if v := os.Getenv("AGEUI_NOTIFICATIONS_CLEANUP_INTERVAL"); v != "" && !explicit["notifications-cleanup-interval"] {
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("invalid AGEUI_NOTIFICATIONS_CLEANUP_INTERVAL")
			}
			c.interval = d
		}
		if c.interval < time.Minute {
			return fmt.Errorf("--notifications-cleanup-interval must be at least 1m")
		}
		return nil
	}
}

// Read the authoritative incident links in the deletion statement, including
// partially recovered groups. Expired entries never displace a newer survivor.
func (s *jobShareStore) cleanupNotifications(ctx context.Context, c notificationRetention, now time.Time) error {
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	active := `SELECT DISTINCT CAST(json_extract(j.value,'$.Item') AS INTEGER) AS id
 FROM ageui_incidents i, json_each(i.snapshot) j WHERE i.cluster_id=$1 AND i.channel='inbox'`
	if s.postgres {
		active = `SELECT DISTINCT (j.value->>'Item')::bigint AS id
 FROM ageui_incidents i CROSS JOIN LATERAL jsonb_each(i.snapshot::jsonb) j WHERE i.cluster_id=$1 AND i.channel='inbox'`
	}
	// Limit the duration of write locks and check leadership for every batch.
	query := `WITH active AS (` + active + `),
 candidates AS (
 SELECT n.id,n.owner,n.is_read,COALESCE(n.updated,n.created) AS touched,
 a.id IS NOT NULL AS protected,
 COALESCE(n.updated,n.created) <= CASE WHEN n.is_read THEN CAST($2 AS BIGINT) ELSE CAST($3 AS BIGINT) END AS expired
 FROM ageui_inbox n LEFT JOIN active a ON a.id=n.id WHERE n.cluster_id=$1),
 ranked AS (
 SELECT id,protected,expired,ROW_NUMBER() OVER (PARTITION BY owner ORDER BY protected DESC,expired,is_read,touched DESC,id DESC) AS priority FROM candidates)
 DELETE FROM ageui_inbox WHERE cluster_id=$1 AND id IN (
 SELECT id FROM ranked WHERE NOT protected AND (expired OR priority>$4) LIMIT 500)`
	for {
		tx, err := workerTx(ctx, s.db)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, query, s.cluster, now.Unix()-86400*int64(c.readDays), now.Unix()-86400*int64(c.unreadDays), c.limit)
		if err != nil {
			tx.Rollback()
			return err
		}
		deleted, err := result.RowsAffected()
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM ageui_inbox_groups WHERE cluster_id=$1 AND (opened<=$2 OR NOT EXISTS
 (SELECT 1 FROM ageui_inbox n WHERE n.cluster_id=$1 AND n.id=ageui_inbox_groups.item_id))`, s.cluster, now.Unix()-aggregationSeconds)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		if m := s.notificationMetrics(); m != nil {
			m.cleaned.Add(float64(deleted))
		}
		if deleted < 500 {
			return nil
		}
	}
}

func (s *jobShareStore) maintainNotifications(ctx context.Context, c notificationRetention) {
	if c.interval <= 0 {
		return
	}
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		started := time.Now()
		run, cancel := context.WithTimeout(ctx, min(c.interval, 5*time.Minute))
		err := s.cleanupNotifications(run, c, started)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if m := s.notificationMetrics(); m != nil {
			m.cleanupDuration.Observe(time.Since(started).Seconds())
			if err == nil {
				m.lastCleanup.SetToCurrentTime()
			} else {
				m.fail("cleanup")
			}
		}
		if err != nil {
			slog.Warn("notification_cleanup_failed", "error_type", fmt.Sprintf("%T", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
