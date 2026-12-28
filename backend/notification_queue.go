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
const aggregationSeconds = 60
const mailLimit = 10
const mailWindowSeconds = 300

var retryDelays = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 4 * time.Hour}

func (s *jobShareStore) initNotifications(ctx context.Context) error {
	for _, stmt := range []string{
		jobWatchSchema, notificationSchema, notificationArraySchema,
		`CREATE TABLE IF NOT EXISTS ageui_mail_budget(cluster_id TEXT NOT NULL, owner TEXT NOT NULL, stamps TEXT NOT NULL, PRIMARY KEY(cluster_id,owner))`,
		`CREATE INDEX IF NOT EXISTS ageui_notification_arrays_updated ON ageui_notification_arrays(cluster_id,updated)`,
		`CREATE TABLE IF NOT EXISTS ageui_notification_queue (
 cluster_id TEXT NOT NULL, id TEXT NOT NULL, owner TEXT NOT NULL, subscription TEXT NOT NULL,
 body TEXT NOT NULL, view_data TEXT, processing INTEGER NOT NULL DEFAULT 0, created BIGINT NOT NULL, due BIGINT NOT NULL, attempts INTEGER NOT NULL,
 PRIMARY KEY(cluster_id,id))`,
		`CREATE INDEX IF NOT EXISTS ageui_mail_batch ON ageui_notification_queue(cluster_id,owner,created) WHERE attempts=0`,
		`CREATE INDEX IF NOT EXISTS ageui_notification_due ON ageui_notification_queue(cluster_id,due,id)`,
		`CREATE TABLE IF NOT EXISTS ageui_notification_checkpoint (
 cluster_id TEXT PRIMARY KEY, source TEXT NOT NULL, position BIGINT NOT NULL, boundary TEXT NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	// Older queued messages stay readable as plain text during upgrades.
	for _, column := range []struct{ name, definition string }{
		{"view_data", "TEXT"}, {"processing", "INTEGER NOT NULL DEFAULT 0"},
	} {
		rows, err := s.db.QueryContext(ctx, "SELECT "+column.name+" FROM ageui_notification_queue WHERE 1=0")
		if err == nil {
			if err = rows.Close(); err != nil {
				return err
			}
			continue
		}
		if _, err = s.db.ExecContext(ctx, "ALTER TABLE ageui_notification_queue ADD COLUMN "+column.name+" "+column.definition); err != nil {
			return err
		}
	}
	return nil
}

// Do not copy addresses to queue rows. A change of address or preferences
// invalidates pending deliveries, including those from previous sessions.
func (sub subscription) fingerprint() string {
	if sub.watchTicket != "" {
		return sub.watchTicket
	}
	// Keep the pre-localization representation for already queued messages.
	value := fmt.Sprintf("%d:%s:%s:{%t %t %t %t %d %d}", sub.updated, sub.Source, sub.Address, sub.Started, sub.Succeeded, sub.Failed, sub.ErrorState, sub.WaitMinutes, sub.RunMinutes)
	// Do not invalidate queued deliveries for existing subscriptions.
	if sub.Held || sub.Suspended || sub.Resumed || sub.Actions {
		value += fmt.Sprintf(":events:%t:%t:%t:%t", sub.Held, sub.Suspended, sub.Resumed, sub.Actions)
	}
	if sub.favoriteNotifications != (favoriteNotifications{}) {
		value += fmt.Sprintf(":favorites:%v", sub.favoriteNotifications)
	}
	if sub.servicePreferences != (servicePreferences{}) {
		value += fmt.Sprintf(":service:%t:%t:%t", sub.subscribed(notificationsData, false), sub.subscribed(notificationsInfrastructure, false), sub.subscribed(notificationsCertificates, false))
	}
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
		for key := range checkpoint.matches {
			zones[key.owner] = time.UTC
		}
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
	if checkpoint != nil {
		if err = s.consumeWatches(ctx, tx, checkpoint, now, origin, zones, nil); err != nil {
			return err
		}
	}
	if checkpoint != nil && len(checkpoint.arrays) > 0 {
		if err = s.mergeArrays(ctx, tx, checkpoint.arrays, subs, mail, now); err != nil {
			return err
		}
	}
	if err = s.queueBatches(ctx, tx, subs, mail, zones, now, origin); err != nil {
		return err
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

// Merge only unclaimed messages from the same subscription. Never change
// the payload of a retry or extend a batch's original deadline.
func (s *jobShareStore) queueBatches(ctx context.Context, tx *sql.Tx, subs map[string]subscription, mail jobMail, zones map[string]*time.Location, now time.Time, origin string) error {
	for owner, b := range mail {
		sub := subs[owner]
		loc := zones[owner]
		if loc == nil {
			loc = time.UTC
		}
		view := b.view(s.cluster, owner, origin, sub.Language, loc)
		due := now.Unix() + aggregationSeconds
		if b.urgent {
			due = now.Unix()
		}
		fingerprint := sub.fingerprint()
		var id, raw string
		var deadline int64
		query := `SELECT id,view_data,due FROM ageui_notification_queue WHERE cluster_id=$1 AND owner=$2 AND subscription=$3 AND attempts=0 AND processing=0 AND view_data IS NOT NULL AND due>$4 AND created>$5 ORDER BY created DESC LIMIT 1`
		if s.postgres {
			query += " FOR UPDATE"
		}
		err := tx.QueryRowContext(ctx, query, s.cluster, owner, fingerprint, now.Unix(), now.Unix()-aggregationSeconds).Scan(&id, &raw, &deadline)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var prior mailView
		merge := err == nil && json.Unmarshal([]byte(raw), &prior) == nil && prior.Zone == view.Zone
		if merge {
			due = min(due, deadline)
			if b.urgent {
				view = mergeViews(view, prior)
			} else {
				view = mergeViews(prior, view)
			}
		}
		data, err := json.Marshal(view)
		if err != nil {
			return err
		}
		if merge {
			_, err = tx.ExecContext(ctx, `UPDATE ageui_notification_queue SET body=$1,view_data=$2,due=$3 WHERE cluster_id=$4 AND id=$5 AND attempts=0`, view.plain(), string(data), due, s.cluster, id)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_queue(cluster_id,id,owner,subscription,body,created,due,attempts,view_data)
 VALUES($1,$2,$3,$4,$5,$6,$7,0,$8)`, s.cluster, rand.Text(), owner, fingerprint, view.plain(), now.Unix(), due, string(data))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func mergeViews(first, second mailView) mailView {
	first.Cards = append(first.Cards, second.Cards...)
	first.Omitted += second.Omitted + max(0, len(first.Cards)-maxNotices)
	first.Cards = first.Cards[:min(len(first.Cards), maxNotices)]
	if first.Omitted > 0 {
		first.More = fmt.Sprintf("... %d %s.", first.Omitted, notificationText(first.Language)("more events"))
	}
	return first
}

// Fold excess first attempts into the same deferred digest. Retried mail
// retains its original message ID and exact contents.
func (s *jobShareStore) deferMail(ctx context.Context, tx *sql.Tx, d delivery, due int64) error {
	var view, prior mailView
	if d.attempts == 1 && json.Unmarshal([]byte(d.viewData), &view) == nil {
		query := `SELECT id,view_data FROM ageui_notification_queue WHERE cluster_id=$1 AND owner=$2 AND subscription=$3 AND due=$4 AND processing=0 AND attempts=0 AND view_data IS NOT NULL ORDER BY created LIMIT 1`
		if s.postgres {
			query += " FOR UPDATE"
		}
		var id, raw string
		err := tx.QueryRowContext(ctx, query, s.cluster, d.owner, d.fingerprint, due).Scan(&id, &raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && json.Unmarshal([]byte(raw), &prior) == nil && prior.Zone == view.Zone {
			merged := mergeViews(prior, view)
			data, err := json.Marshal(merged)
			if err != nil {
				return err
			}
			result, err := tx.ExecContext(ctx, "DELETE FROM ageui_notification_queue WHERE cluster_id=$1 AND id=$2 AND attempts=$3", s.cluster, d.id, d.attempts)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n == 0 {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE ageui_notification_queue SET body=$1,view_data=$2 WHERE cluster_id=$3 AND id=$4", merged.plain(), string(data), s.cluster, id)
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE ageui_notification_queue SET processing=0,attempts=attempts-1,due=$1 WHERE cluster_id=$2 AND id=$3 AND attempts=$4`, due, s.cluster, d.id, d.attempts)
	return err
}

// Reserve a sliding-window slot before SMTP, including retries. A deferred
// claim does not consume an attempt. The budget survives a change of leader.
func (s *jobShareStore) reserveMail(ctx context.Context, d delivery, now int64) (bool, error) {
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRowContext(ctx, `INSERT INTO ageui_mail_budget(cluster_id,owner,stamps) VALUES($1,$2,'[]')
 ON CONFLICT(cluster_id,owner) DO UPDATE SET owner=excluded.owner RETURNING stamps`, s.cluster, d.owner).Scan(&raw)
	if err != nil {
		return false, err
	}
	var stamps []int64
	if err = json.Unmarshal([]byte(raw), &stamps); err != nil {
		return false, err
	}
	live := stamps[:0]
	for _, v := range stamps {
		if v > now-mailWindowSeconds {
			live = append(live, v)
		}
	}
	if len(live) >= mailLimit {
		err = s.deferMail(ctx, tx, d, live[0]+mailWindowSeconds)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	data, _ := json.Marshal(append(live, now))
	_, err = tx.ExecContext(ctx, "UPDATE ageui_mail_budget SET stamps=$1 WHERE cluster_id=$2 AND owner=$3", string(data), s.cluster, d.owner)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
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
	err = tx.QueryRowContext(ctx, `UPDATE ageui_notification_queue SET due=$1,processing=1,attempts=attempts+1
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
		var result sql.Result
		result, err = tx.ExecContext(ctx, "DELETE FROM ageui_notification_queue WHERE cluster_id=$1 AND id=$2 AND attempts=$3", s.cluster, d.id, d.attempts)
		if err == nil && strings.HasPrefix(d.fingerprint, "watch:") {
			if n, e := result.RowsAffected(); e != nil {
				return e
			} else if n == 1 {
				_, err = tx.ExecContext(ctx, "DELETE FROM ageui_job_watches WHERE cluster_id=$1 AND ticket=$2 AND channel='queued'", s.cluster, d.fingerprint)
			}
		}
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE ageui_notification_queue SET due=$1,processing=0 WHERE cluster_id=$2 AND id=$3 AND attempts=$4", next.Unix(), s.cluster, d.id, d.attempts)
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
	sub, err := s.deliverySubscription(ctx, d)
	if err != nil {
		return false, err
	}
	if ticket, ok := strings.CutPrefix(d.fingerprint, "announcement:"); ok {
		_, hash, _ := strings.Cut(ticket, ":")
		valid, err := a.validAnnouncementMail(ctx, d, now.Unix())
		if err != nil {
			return false, err
		}
		if !valid || !sub.Announcements || hash != sub.fingerprint() {
			return true, s.finishDelivery(ctx, d, time.Time{})
		}
		sub.watchTicket = d.fingerprint
	}
	if ticket, service := strings.CutPrefix(d.fingerprint, "service:"); service {
		category, hash, ok := strings.Cut(ticket, ":")
		p := servicePermissions[category]
		ac, err := a.noticeAccess(ctx, d.owner, true)
		if err != nil {
			return false, err
		}
		if !ok || !ac.can(p) || !sub.subscribed(p, false) || hash != sub.fingerprint() {
			return true, s.finishDelivery(ctx, d, time.Time{})
		}
		sub.watchTicket = d.fingerprint
	}
	var metrics *emailMetrics
	if a.monitor != nil {
		metrics = a.monitor.email
	}
	ok := mailbox(sub.Address)
	if !ok || sub.fingerprint() != d.fingerprint || now.Unix()-d.created >= 86400 || d.attempts > len(retryDelays)+1 {
		err = s.finishDelivery(ctx, d, time.Time{})
		if err == nil && metrics != nil && ok && sub.fingerprint() == d.fingerprint {
			if now.Unix()-d.created >= 86400 {
				metrics.expired.Inc()
			} else {
				metrics.failed.Inc()
			}
		}
		return true, err
	}
	allowed, err := s.reserveMail(ctx, d, now.Unix())
	if err != nil || !allowed {
		return err == nil, err
	}
	headline, _, _ := strings.Cut(d.body, "\r\n")
	if metrics != nil && d.attempts > 1 {
		metrics.retries.Inc()
	}
	start := time.Now()
	err = a.mailer.send(ctx, sub.Address, "AgeUI — "+mailLabel(headline), d.body, queuedHTML(d.viewData), d.id)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	a.observeDelivery(start, "delivery", err)
	var next time.Time
	if delay := retryDelivery(err, d.attempts); delay > 0 {
		next = now.Add(delay)
		slog.Warn("job_notification_retry", "reason", smtpReason(err), "attempt", d.attempts, "delay", delay)
	} else if err != nil {
		if metrics != nil {
			metrics.failed.Inc()
		}
		slog.Warn("job_notification_failed", "reason", smtpReason(err), "attempt", d.attempts)
	}
	return true, s.finishDelivery(ctx, d, next)
}

func (a *application) deliverNotifications(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sent, err := a.deliverNotification(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			a.emailDBError("notification_queue_failed")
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
