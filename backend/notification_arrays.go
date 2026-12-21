package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const notificationArraySchema = `CREATE TABLE IF NOT EXISTS ageui_notification_arrays (
 cluster_id TEXT NOT NULL, owner TEXT NOT NULL,job_id BIGINT NOT NULL,submitted BIGINT NOT NULL,
 subscription TEXT NOT NULL, task_range TEXT NOT NULL, progress TEXT NOT NULL,updated BIGINT NOT NULL,
 PRIMARY KEY(cluster_id,owner,job_id,submitted))`

type arrayKey struct {
	owner string
	historyJobKey
}
type taskRange struct {
	spec               string
	first, step, total int64
}

// Recognize only explicit numeric qsub ranges, without expanding them or
// retaining the command. Do not infer the array size from the largest ID.
func submittedRange(command string) taskRange {
	fields := strings.Fields(command)
	if len(fields) < 3 || filepath.Base(fields[0]) != "qsub" {
		return taskRange{}
	}
	for i := 1; i < len(fields)-1; i++ {
		// Stop before the script: its own arguments may also contain -t.
		switch fields[i] {
		case "-cwd", "-V", "-h", "-hard", "-soft", "-terse", "-clear", "-verify":
			continue
		case "-pe":
			i += 2
			continue
		case "-N", "-q", "-l", "-o", "-e", "-b", "-j", "-m", "-M", "-v", "-A", "-P", "-p", "-S", "-wd", "-sync", "-tc", "-hold_jid", "-hold_jid_ad", "-binding", "-shell", "-r", "-R", "-ac":
			i++
			continue
		case "-t":
		default:
			return taskRange{}
		}
		spec := fields[i+1]
		bounds, stride, ok := strings.Cut(spec, ":")
		if !ok {
			stride = "1"
		}
		low, high, ok := strings.Cut(bounds, "-")
		if !ok {
			high = low
		}
		first, e1 := strconv.ParseInt(low, 10, 32)
		last, e2 := strconv.ParseInt(high, 10, 32)
		step, e3 := strconv.ParseInt(stride, 10, 32)
		if e1 != nil || e2 != nil || e3 != nil || first < 1 || last < first || step < 1 || len(spec) > 34 {
			return taskRange{}
		}
		count := (last-first)/step + 1
		if count > 1000000 {
			return taskRange{}
		}
		return taskRange{spec, first, step, count}
	}
	return taskRange{}
}

type taskUsage struct {
	started, ended int64
	failed         bool
	cpu            *float64
	vmem           float64
}

type arrayUpdate struct {
	name  string
	span  taskRange
	tasks map[int64]taskUsage
}

func (u *arrayUpdate) record(id int64, n jobNotice, span taskRange) {
	if u.tasks == nil {
		u.name = mailLabel(n.name)
		span.spec = strings.Clone(span.spec)
		u.span = span
		u.tasks = make(map[int64]taskUsage)
	}
	if u.span != span || span.total == 0 || id < span.first || (id-span.first)%span.step != 0 || (id-span.first)/span.step >= span.total {
		u.span = taskRange{}
	}
	// Use one result for a repeated task in this update.
	u.tasks[id] = taskUsage{n.started, n.ended, n.exit != 0 || n.failed != 0, n.cpu, n.vmem}
}

func (u *arrayUpdate) merge(a *arraySummary, sub subscription) bool {
	notify := false
	for id, n := range u.tasks {
		if u.span.total > 0 {
			idx := (id - u.span.first) / u.span.step
			bit := byte(1 << (idx % 8))
			if a.Seen[idx/8]&bit != 0 {
				continue
			}
			a.Seen[idx/8] |= bit
		}
		a.add(id, n)
		notify = notify || (n.failed && sub.Failed) || (!n.failed && sub.Succeeded)
	}
	return notify
}

// Progress, queued messages and the accounting offset share one transaction.
func (s *jobShareStore) mergeArrays(ctx context.Context, tx *sql.Tx, arrays map[arrayKey]*arrayUpdate, subs map[string]subscription, mail jobMail, now time.Time) error {
	for key, u := range arrays {
		sub := subs[key.owner]
		span := u.span
		var a arraySummary
		if span.total > 0 {
			var data string
			err := tx.QueryRowContext(ctx, `SELECT progress FROM ageui_notification_arrays WHERE cluster_id=$1 AND owner=$2 AND job_id=$3 AND submitted=$4 AND subscription=$5 AND task_range=$6`, s.cluster, key.owner, key.id, key.submitted, sub.fingerprint(), span.spec).Scan(&data)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			size := (int(span.total) + 7) / 8
			if err != nil || json.Unmarshal([]byte(data), &a) != nil || a.Total != int(span.total) || len(a.Seen) != size {
				a = arraySummary{Total: int(span.total), Seen: make([]byte, size)}
			}
		}
		if u.merge(&a, sub) {
			mail.add(key.owner, a.notice(key.historyJobKey, u.name))
		}
		if span.total == 0 {
			continue
		}
		data, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_notification_arrays(cluster_id,owner,job_id,submitted,subscription,task_range,progress,updated) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(cluster_id,owner,job_id,submitted) DO UPDATE SET subscription=excluded.subscription,task_range=excluded.task_range,progress=excluded.progress,updated=excluded.updated`, s.cluster, key.owner, key.id, key.submitted, sub.fingerprint(), span.spec, string(data), now.Unix())
		if err != nil {
			return err
		}
	}
	return nil
}
