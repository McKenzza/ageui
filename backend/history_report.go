package main

import (
	"context"
	"database/sql"
	"sort"
	"strconv"
	"strings"
	"time"
)

type monthlyUsage struct {
	Month string `json:"month"`
	Jobs  int64  `json:"jobs"`
	historyReportRow
}

type usageKey struct{ month, queue string }
type usageBuckets map[usageKey]*monthlyUsage

func (b usageBuckets) bucket(timestamp int64, queue string) *monthlyUsage {
	k := usageKey{time.Unix(timestamp, 0).UTC().Format("2006-01"), queue}
	if b[k] == nil {
		b[k] = &monthlyUsage{Month: k.month, historyReportRow: historyReportRow{Queue: queue}}
	}
	return b[k]
}

func (row *monthlyUsage) add(count int64, runtime, cpu *float64) {
	row.Executions += count
	if runtime != nil {
		if row.RuntimeSeconds == nil {
			row.RuntimeSeconds = new(float64)
		}
		*row.RuntimeSeconds += *runtime
	}
	if cpu != nil {
		if row.CPUSeconds == nil {
			row.CPUSeconds = new(float64)
		}
		*row.CPUSeconds += *cpu
	}
}

// Jobs are attributed once, by their latest completion. Usage is attributed
// to the actual completion day and queue of each execution, including retries.
func (a *historyArchive) monthlyReport(ctx context.Context, owner string, f historyFilters) (result []monthlyUsage, err error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_report", time.Now(), &err)
	}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	buckets := usageBuckets{}
	queueExpr := "json_extract(payload,'$.queue')"
	if a.postgres {
		queueExpr = "payload::json->>'queue'"
	}
	where, args := applyHistoryFilters(" FROM ageui_history_job WHERE cluster=$1 AND owner_name=$2 AND valid_until IS NULL", []any{a.cluster, owner}, f)
	rows, err := tx.QueryContext(ctx, "SELECT ended-ended%86400,"+queueExpr+",COUNT(*)"+where+" GROUP BY 1,2", args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var day, count int64
		var queue string
		if err := rows.Scan(&day, &queue, &count); err != nil {
			rows.Close()
			return nil, err
		}
		buckets.bucket(day, queue).Jobs += count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if f.query == "" && f.node == "" && f.result == "" {
		err = buckets.daily(ctx, tx, a.cluster, owner, f)
	} else {
		err = a.filteredUsage(ctx, tx, buckets, owner, f)
	}
	if err != nil {
		return nil, err
	}
	result = make([]monthlyUsage, 0, len(buckets))
	for _, r := range buckets {
		result = append(result, *r)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Month == result[j].Month {
			return result[i].Queue < result[j].Queue
		}
		return result[i].Month > result[j].Month
	})
	return result, nil
}

func (b usageBuckets) daily(ctx context.Context, tx *sql.Tx, cluster, owner string, f historyFilters) error {
	rows, err := tx.QueryContext(ctx, `SELECT day_start,queue_name,executions,runtime_seconds,cpu_seconds
 FROM ageui_history_daily WHERE cluster=$1 AND owner_name=$2 AND day_start>=$3 AND day_start<$4`, cluster, owner, f.from, f.until)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var day int64
		var r historyReportRow
		if err := rows.Scan(&day, &r.Queue, &r.Executions, &r.RuntimeSeconds, &r.CPUSeconds); err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(r.Queue), f.queue) {
			b.bucket(day, r.Queue).add(r.Executions, r.RuntimeSeconds, r.CPUSeconds)
		}
	}
	return rows.Err()
}

// Daily rollups lack job, node and outcome dimensions. Filter the job index
// before reading records, ordered by block to keep only one decoded block.
func (a *historyArchive) filteredUsage(ctx context.Context, tx *sql.Tx, b usageBuckets, owner string, f historyFilters) error {
	filters := f
	filters.queue = ""
	filters.until = 0
	filters.from = 0
	where, args := applyHistoryFilters(" FROM ageui_history_job WHERE cluster=$1 AND owner_name=$2 AND valid_until IS NULL AND ended>=$3", []any{a.cluster, owner, f.from}, filters)
	args = append(args, f.until)
	rows, err := tx.QueryContext(ctx, `SELECT e.job_id,e.submitted,e.block_path,e.record_offset,e.record_length
 FROM ageui_history_execution e JOIN (SELECT cluster,owner_name,job_id,submitted`+where+`) j
 USING(cluster,owner_name,job_id,submitted)
 WHERE e.cluster=$1 AND e.owner_name=$2 AND e.ended>=$3 AND e.ended<$`+strconv.Itoa(len(args))+`
 ORDER BY e.block_path,e.record_offset`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var block string
	var data []byte
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var k historyJobKey
		var ref archiveRecordRef
		if err := rows.Scan(&k.id, &k.submitted, &ref.block, &ref.offset, &ref.length); err != nil {
			return err
		}
		if data == nil || block != ref.block {
			data, err = a.readBlock(ref.block, nil)
			if err != nil {
				return err
			}
			block = ref.block
		}
		line, job, err := ref.decode(data, owner, k)
		if err != nil {
			return err
		}
		if !strings.Contains(strings.ToLower(job.Queue), f.queue) {
			continue
		}
		cols := strings.SplitN(line, ":", 38)
		b.bucket(job.Ended, job.Queue).add(1, accountingRuntime(cols, job), accountingCPU(cols))
	}
	return rows.Err()
}
