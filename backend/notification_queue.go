package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"strings"
	"time"
)

// The lease exceeds the maximum SMTP timeout. It also recovers a delivery
// abandoned when the process stopped or a different replica became leader.
const deliveryLease = time.Minute

var retryDelays = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 4 * time.Hour}

func (s *jobShareStore) initNotifications(ctx context.Context) error {
	for _, stmt := range []string{
		notificationSchema, notificationArraySchema,
		`CREATE INDEX IF NOT EXISTS ageui_notification_arrays_updated ON ageui_notification_arrays(cluster_id,updated)`,
		`CREATE TABLE IF NOT EXISTS ageui_notification_queue (
 cluster_id TEXT NOT NULL, id TEXT NOT NULL, owner TEXT NOT NULL, subscription TEXT NOT NULL,
 body TEXT NOT NULL, view_data TEXT, created BIGINT NOT NULL, due BIGINT NOT NULL, attempts INTEGER NOT NULL,
 PRIMARY KEY(cluster_id,id))`,
		`CREATE INDEX IF NOT EXISTS ageui_notification_due ON ageui_notification_queue(cluster_id,due,id)`,
		`CREATE TABLE IF NOT EXISTS ageui_notification_checkpoint (
 cluster_id TEXT PRIMARY KEY, source TEXT NOT NULL, position BIGINT NOT NULL, boundary TEXT NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	// Older queued messages stay readable as plain text during upgrades.
	rows, err := s.db.QueryContext(ctx, "SELECT view_data FROM ageui_notification_queue WHERE 1=0")
	if err == nil {
		return rows.Close()
	}
	_, err = s.db.ExecContext(ctx, "ALTER TABLE ageui_notification_queue ADD COLUMN view_data TEXT")
	return err
}

// Do not copy addresses to queue rows. A change of address or preferences
// invalidates pending deliveries, including those from previous sessions.
func (sub subscription) fingerprint() string {
	// Keep the pre-localization representation for already queued messages.
	value := fmt.Sprintf("%d:%s:%s:{%t %t %t %t %d %d}", sub.updated, sub.Source, sub.Address, sub.Started, sub.Succeeded, sub.Failed, sub.ErrorState, sub.WaitMinutes, sub.RunMinutes)
	if sub.Language != "" {
		value += ":" + sub.Language
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func (s *jobShareStore) enqueue(ctx context.Context, subs map[string]subscription, mail jobMail, path string, checkpoint *notificationWatcher, now time.Time, origin string) error {
	if len(mail) == 0 && checkpoint == nil {
		return nil
	}
	zones := make(map[string]*time.Location)
	for owner := range mail {
		zones[owner] = time.UTC
	}
	if checkpoint != nil {
		for key := range checkpoint.arrays {
			zones[key.owner] = time.UTC
		}
	}
	for owner := range zones {
		zone, _ := s.profileZone(ctx, owner, "", false)
		loc, err := profileLocation(zone)
		if err != nil {
			loc = time.UTC
		}
		zones[owner] = loc
	}
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if checkpoint != nil && len(checkpoint.arrays) > 0 {
		if err = s.mergeArrays(ctx, tx, checkpoint.arrays, subs, mail, now); err != nil {
			return err
		}
	}
	for owner, b := range mail {
		view := b.view(s.cluster, owner, origin, subs[owner].Language, zones[owner])
		data, err := json.Marshal(view)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_queue(cluster_id,id,owner,subscription,body,created,due,attempts,view_data)
 VALUES($1,$2,$3,$4,$5,$6,$6,0,$7)`, s.cluster, rand.Text(), owner, subs[owner].fingerprint(), view.plain(), now.Unix(), string(data))
		if err != nil {
			return err
		}
	}
	if checkpoint != nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_checkpoint(cluster_id,source,position,boundary) VALUES($1,$2,$3,$4)
 ON CONFLICT(cluster_id) DO UPDATE SET source=excluded.source,position=excluded.position,boundary=excluded.boundary`, s.cluster, path, checkpoint.offset, checkpoint.boundary)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

type delivery struct {
	id, owner, fingerprint, body, viewData string
	created                                int64
	attempts                               int
}

func (s *jobShareStore) claimDelivery(ctx context.Context, now time.Time) (delivery, error) {
	var d delivery
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `UPDATE ageui_notification_queue SET due=$1,attempts=attempts+1
 WHERE cluster_id=$2 AND due<=$3 AND id=(SELECT id FROM ageui_notification_queue WHERE cluster_id=$2 AND due<=$3 ORDER BY due,id LIMIT 1)
 RETURNING id,owner,subscription,body,created,attempts,COALESCE(view_data,'')`, now.Add(deliveryLease).Unix(), s.cluster, now.Unix()).Scan(&d.id, &d.owner, &d.fingerprint, &d.body, &d.created, &d.attempts, &d.viewData)
	if err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (s *jobShareStore) finishDelivery(ctx context.Context, d delivery, next time.Time) error {
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A late response cannot overwrite a subsequent attempt.
	if next.IsZero() {
		_, err = tx.ExecContext(ctx, "DELETE FROM ageui_notification_queue WHERE cluster_id=$1 AND id=$2 AND attempts=$3", s.cluster, d.id, d.attempts)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE ageui_notification_queue SET due=$1 WHERE cluster_id=$2 AND id=$3 AND attempts=$4", next.Unix(), s.cluster, d.id, d.attempts)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func retryDelivery(err error, attempt int) time.Duration {
	var reply *textproto.Error
	if err == nil || attempt > len(retryDelays) || (errors.As(err, &reply) && reply.Code >= 500 && reply.Code < 600) {
		return 0
	}
	return retryDelays[attempt-1]
}

func (a *application) deliverNotification(ctx context.Context, now time.Time) (bool, error) {
	s := a.shares
	d, err := s.claimDelivery(ctx, now)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// SMTP must never hold a transaction or block collection of new events.
	current, err := s.subscriptions(ctx, d.owner)
	if err != nil {
		return false, err
	}
	sub, ok := current[d.owner]
	if !ok || sub.fingerprint() != d.fingerprint || now.Unix()-d.created >= 86400 || d.attempts > len(retryDelays)+1 {
		return true, s.finishDelivery(ctx, d, time.Time{})
	}
	headline, _, _ := strings.Cut(d.body, "\r\n")
	err = a.mailer.send(ctx, sub.Address, "AgeUI — "+mailLabel(headline), d.body, queuedHTML(d.viewData), d.id)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var next time.Time
	if delay := retryDelivery(err, d.attempts); delay > 0 {
		next = now.Add(delay)
		slog.Warn("job_notification_retry", "attempt", d.attempts, "delay", delay)
	} else if err != nil {
		slog.Warn("job_notification_failed", "attempt", d.attempts)
	}
	return true, s.finishDelivery(ctx, d, next)
}

func (a *application) deliverNotifications(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sent, err := a.deliverNotification(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			slog.Warn("notification_queue_failed")
		} else if sent {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
