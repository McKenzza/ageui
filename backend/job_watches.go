package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A channel is consumed in the transaction that advances its accounting
// checkpoint. A queued email keeps its recipient until the last attempt.
const jobWatchSchema = `CREATE TABLE IF NOT EXISTS ageui_job_watches (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL, job_id BIGINT NOT NULL, submitted BIGINT NOT NULL,
 channel TEXT NOT NULL, ticket TEXT NOT NULL, position BIGINT NOT NULL, address TEXT NOT NULL, language TEXT NOT NULL,
 PRIMARY KEY(cluster_id,owner,job_id,submitted,channel), UNIQUE(cluster_id,ticket))`

type watchChannels struct {
	Inbox bool `json:"inbox"`
	Email bool `json:"email"`
}

func (a *application) activeWatchTarget(ctx context.Context, key jobShareKey) (bool, error) {
	jobs, stale, _, _ := a.jobs.forOwner(key.owner)
	if stale {
		return false, errors.New("stale job list")
	}
	for _, j := range jobs {
		if int64(j.ID) != key.id {
			continue
		}
		if j.Tasks != "" || j.SubmittedAt > 0 && j.SubmittedAt != key.submitted {
			return false, nil
		}
		fields, err := a.jobDetails(ctx, j.ID)
		if err != nil || !verifiedJobDetails(fields, key.owner, j.ID) {
			return false, err
		}
		var stamp int64
		for _, f := range fields {
			if f.Name == "submission_time" {
				stamp = shareSubmissionTime(f.Value)
			}
		}
		if stamp == 0 {
			stamp = j.SubmittedAt
		}
		return stamp == key.submitted, nil
	}
	return false, nil
}

// Read the visible page in one query without running qstat for each row.
func (s *jobShareStore) pageJobWatches(ctx context.Context, owner string, ids []int64) ([][2]int64, error) {
	if err := s.ensureInbox(ctx); err != nil {
		return nil, err
	}
	args := []any{s.cluster, owner}
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		placeholders[i] = "$" + strconv.Itoa(i+3)
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT job_id,submitted FROM ageui_job_watches
 WHERE cluster_id=$1 AND owner=$2 AND channel IN ('inbox','email') AND job_id IN (`+strings.Join(placeholders, ",")+") ORDER BY job_id,submitted", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	watches := [][2]int64{}
	for rows.Next() {
		var pair [2]int64
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		watches = append(watches, pair)
	}
	return watches, rows.Err()
}

func (a *application) serveJobWatch(w http.ResponseWriter, r *http.Request, owner, token string) {
	s := a.shares
	if s == nil {
		http.NotFound(w, r)
		return
	}
	bad := func() { writeError(w, 400, "invalid_watch", "Некорректная подписка.") }
	q := r.URL.Query()
	if r.Method == http.MethodGet && q.Has("ids") {
		values := strings.Split(q.Get("ids"), ",")
		if len(q) != 1 || len(q["ids"]) != 1 || len(values) > 50 {
			bad()
			return
		}
		ids := make([]int64, len(values))
		for i, value := range values {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 {
				bad()
				return
			}
			ids[i] = id
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		watches, err := s.pageJobWatches(ctx, owner, ids)
		if err != nil {
			haUnavailable(w)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, watches)
		return
	}
	id, e1 := strconv.ParseInt(q.Get("id"), 10, 64)
	submitted, e2 := strconv.ParseInt(q.Get("submitted"), 10, 64)
	if len(q) != 2 || len(q["id"]) != 1 || len(q["submitted"]) != 1 || e1 != nil || e2 != nil || id <= 0 || submitted <= 0 {
		bad()
		return
	}
	key := jobShareKey{owner: owner, id: id, submitted: submitted}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	if err := s.ensureInbox(ctx); err != nil {
		haUnavailable(w)
		return
	}
	if r.Method == http.MethodGet {
		var channels watchChannels
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN channel='inbox' THEN 1 END)>0,COUNT(CASE WHEN channel='email' THEN 1 END)>0 FROM ageui_job_watches WHERE cluster_id=$1 AND owner=$2 AND job_id=$3 AND submitted=$4`, s.cluster, owner, id, submitted).Scan(&channels.Inbox, &channels.Email)
		if err != nil {
			haUnavailable(w)
			return
		}
		writeJSON(w, 200, channels)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil {
		bad()
		return
	}
	form := r.PostForm
	for _, name := range []string{"inbox", "email"} {
		if len(form[name]) != 1 || form.Get(name) != "0" && form.Get(name) != "1" {
			bad()
			return
		}
	}
	lang := form.Get("language")
	if len(form) != 3 || len(form["language"]) != 1 || !(jobNotifications{Language: lang}).valid() {
		bad()
		return
	}
	channels := watchChannels{Inbox: form.Get("inbox") == "1", Email: form.Get("email") == "1"}
	var address string
	if channels.Email {
		email, _, err := a.sessionEmail(ctx, token)
		if err != nil {
			haUnavailable(w)
			return
		}
		if a.mailer == nil || !mailbox(email.Address) {
			writeError(w, 409, "email_missing", "Почта недоступна.")
			return
		}
		address = email.Address
	}
	var offset int64
	if channels.Inbox || channels.Email {
		info, err := a.accounting.remote.stat(ctx, a.accountingFile)
		if err != nil || !info.Mode().IsRegular() {
			haUnavailable(w)
			return
		}
		offset = info.Size()
		valid, err := a.activeWatchTarget(ctx, key)
		if err != nil {
			haUnavailable(w)
			return
		}
		if !valid {
			writeError(w, 404, "job_not_found", "Задача недоступна.")
			return
		}
		if !a.sessionValid(w, r, token) {
			return
		}
	}
	if err := s.saveJobWatch(ctx, key, channels, address, lang, offset); err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, channels)
}

func (s *jobShareStore) saveJobWatch(ctx context.Context, k jobShareKey, c watchChannels, address, lang string, offset int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, channel := range []string{"inbox", "email"} {
		if channel == "inbox" && !c.Inbox || channel == "email" && !c.Email {
			_, err = tx.ExecContext(ctx, "DELETE FROM ageui_job_watches WHERE cluster_id=$1 AND owner=$2 AND job_id=$3 AND submitted=$4 AND channel=$5", s.cluster, k.owner, k.id, k.submitted, channel)
		} else {
			recipient := ""
			if channel == "email" {
				recipient = address
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO ageui_job_watches(cluster_id,owner,job_id,submitted,channel,ticket,position,address,language)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(cluster_id,owner,job_id,submitted,channel) DO UPDATE SET ticket=excluded.ticket,address=excluded.address,language=excluded.language`, s.cluster, k.owner, k.id, k.submitted, channel, "watch:"+rand.Text(), offset, recipient, lang)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

type watchedJob struct {
	ticket, language string
	position         int64
	notice           jobNotice
}

func (s *jobShareStore) jobWatches(ctx context.Context, inApp bool) (map[jobShareKey]watchedJob, error) {
	channel := "email"
	if inApp {
		channel = "inbox"
	}
	rows, err := s.db.QueryContext(ctx, "SELECT owner,job_id,submitted,ticket,language,position FROM ageui_job_watches WHERE cluster_id=$1 AND channel=$2", s.cluster, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	watches := map[jobShareKey]watchedJob{}
	for rows.Next() {
		var k jobShareKey
		var watch watchedJob
		if err = rows.Scan(&k.owner, &k.id, &k.submitted, &watch.ticket, &watch.language, &watch.position); err != nil {
			return nil, err
		}
		watches[k] = watch
	}
	return watches, rows.Err()
}

func (s *jobShareStore) consumeWatches(ctx context.Context, tx *sql.Tx, w *notificationWatcher, now time.Time, origin string, zones map[string]*time.Location, stats *noticeStats) error {
	for key, match := range w.matches {
		query := "DELETE FROM ageui_job_watches WHERE cluster_id=$1 AND ticket=$2 AND channel='inbox'"
		if !w.inApp {
			query = "UPDATE ageui_job_watches SET channel='queued' WHERE cluster_id=$1 AND ticket=$2 AND channel='email'"
		}
		result, err := tx.ExecContext(ctx, query, s.cluster, match.ticket)
		if err != nil {
			return err
		}
		// A concurrent edit must not skip the global preference for this record.
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.New("job watch changed")
		}
		if w.inApp {
			if err = s.insertInbox(ctx, tx, key.owner, jobInboxItem(match.notice), now.Unix()); err != nil {
				return err
			}
			stats.created++
			stats.completions = true
			stats.oldest = max(stats.oldest, now.Unix()-match.notice.ended)
		} else {
			mail := jobMail{}
			mail.add(key.owner, match.notice)
			mail[key.owner].urgent = true
			sub := subscription{watchTicket: match.ticket, jobNotifications: jobNotifications{Language: match.language}}
			if err = s.queueBatches(ctx, tx, map[string]subscription{key.owner: sub}, mail, zones, now, origin); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *jobShareStore) deliverySubscription(ctx context.Context, d delivery) (subscription, error) {
	if !strings.HasPrefix(d.fingerprint, "watch:") {
		subs, err := s.subscriptions(ctx, d.owner)
		return subs[d.owner], err
	}
	var sub subscription
	err := s.db.QueryRowContext(ctx, "SELECT address FROM ageui_job_watches WHERE cluster_id=$1 AND owner=$2 AND ticket=$3 AND channel='queued'", s.cluster, d.owner, d.fingerprint).Scan(&sub.Address)
	if errors.Is(err, sql.ErrNoRows) {
		return sub, nil
	}
	if err == nil && mailbox(sub.Address) {
		sub.watchTicket = d.fingerprint
	}
	return sub, err
}
