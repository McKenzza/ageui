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
	Usage  *rollupUsage `json:"usage,omitempty"`
	Month  string       `json:"month,omitempty"`
	Period string       `json:"period"`
	Stats  *reportStats `json:"stats,omitempty"`
	Jobs   int64        `json:"jobs"`
	historyReportRow
}

type usageKey struct{ period, queue string }
type usageBuckets struct {
	rows     map[usageKey]*monthlyUsage
	group    string
	analysis *reportAnalysis
	location *time.Location
}

func (b usageBuckets) bucket(timestamp int64, queue string) *monthlyUsage {
	date := time.Unix(timestamp, 0).In(b.location)
	period := date.Format("2006-01")
	switch b.group {
	case "week":
		year, month, day := date.Date()
		period = time.Date(year, month, day-(int(date.Weekday())+6)%7, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	case "day":
		period = date.Format(time.DateOnly)
	}
	k := usageKey{period, queue}
	if b.rows[k] == nil {
		row := &monthlyUsage{Period: period, historyReportRow: historyReportRow{Queue: queue}}
		if b.group == "month" {
			row.Month = period
		}
		if b.analysis != nil {
			row.Stats = &reportStats{}
		}
		b.rows[k] = row
	}
	return b.rows[k]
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
func (a *historyArchive) periodReport(ctx context.Context, owner string, f historyFilters, group string, analysis *reportAnalysis, loc *time.Location) (result []monthlyUsage, err error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_report", time.Now(), &err)
	}
	return runHistoryReport(ctx, a, func(ctx context.Context, tx *sql.Tx) ([]monthlyUsage, error) {
		if analysis != nil {
			*analysis = reportAnalysis{first: make(map[attemptKey]firstAttempt)}
		}
		buckets := usageBuckets{make(map[usageKey]*monthlyUsage), group, analysis, loc}
		used, err := a.rollupReport(ctx, tx, buckets, owner, f)
		if err != nil {
			return nil, err
		}
		if !used {
			if err = a.readReport(ctx, tx, buckets, owner, f); err != nil {
				return nil, err
			}
		}
		result := make([]monthlyUsage, 0, len(buckets.rows))
		for _, r := range buckets.rows {
			if r.Stats != nil {
				r.Stats.finish()
			}
			result = append(result, *r)
		}
		sort.Slice(result, func(i, j int) bool {
			if result[i].Period == result[j].Period {
				return result[i].Queue < result[j].Queue
			}
			return result[i].Period > result[j].Period
		})
		return result, nil
	})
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
		if f.matchesQueue(r.Queue) {
			b.bucket(day, r.Queue).add(r.Executions, r.RuntimeSeconds, r.CPUSeconds)
		}
	}
	return rows.Err()
}

// Daily rollups lack job, node and outcome dimensions. Filter the job index
// before reading records, ordered by block to keep only one decoded block.
func (a *historyArchive) filteredUsage(ctx context.Context, tx *sql.Tx, b usageBuckets, owner string, f historyFilters) error {
	return a.scanExecutions(ctx, tx, owner, f, func(position int64, job historyJob, line string) error {
		cols := strings.SplitN(line, ":", 38)
		row := b.bucket(job.Ended, job.Queue)
		runtime, cpu := accountingRuntime(cols, job), accountingCPU(cols)
		row.add(1, runtime, cpu)
		if b.analysis != nil {
			if b.analysis.Totals.Success+b.analysis.Totals.Errors >= maxAnalysedExecutions {
				return errAnalysisTooLarge
			}
			b.analysis.observe(row, job, position, cols, runtime, cpu)
		}
		return nil
	})
}

func (a *historyArchive) scanExecutions(ctx context.Context, tx *sql.Tx, owner string, f historyFilters, visit func(int64, historyJob, string) error) error {
	filters := f
	filters.queue = ""
	filters.queues = nil
	filters.until = 0
	filters.from = 0
	// Only job-level predicates need the current job index. Joining it for
	// every execution can cause a quadratic scan on freshly imported partitions.
	conditions, args := applyHistoryFilters("", []any{a.cluster, owner, f.from}, filters)
	join := ""
	if conditions != "" {
		join = ` JOIN (SELECT cluster,owner_name,job_id,submitted FROM ageui_history_job
 WHERE cluster=$1 AND owner_name=$2 AND valid_until IS NULL AND ended>=$3` + conditions + `) j
 USING(cluster,owner_name,job_id,submitted)`
	}
	args = append(args, f.until)
	order := " ORDER BY e.block_path,e.record_offset"
	if a.postgres {
		order = ""
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.position,e.job_id,e.submitted,e.`+a.recordColumn()+`,e.record_offset,e.record_length
 FROM ageui_history_execution e`+join+`
 WHERE e.cluster=$1 AND e.owner_name=$2 AND e.ended>=$3 AND e.ended<$`+strconv.Itoa(len(args))+order, args...)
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
		var position int64
		var k historyJobKey
		var ref archiveRecordRef
		if err := rows.Scan(&position, &k.id, &k.submitted, ref.recordTarget(a.postgres), &ref.offset, &ref.length); err != nil {
			return err
		}
		if a.postgres {
			data = ref.raw
		} else if data == nil || block != ref.block {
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
		if !f.matchesQueue(job.Queue) {
			continue
		}
		if err := visit(position, job, line); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (a *historyArchive) readReport(ctx context.Context, tx *sql.Tx, buckets usageBuckets, owner string, f historyFilters) error {
	queueExpr := "json_extract(payload,'$.queue')"
	if a.postgres {
		queueExpr = "payload::json->>'queue'"
	}
	where, args := applyHistoryFilters(" FROM ageui_history_job WHERE cluster=$1 AND owner_name=$2 AND valid_until IS NULL", []any{a.cluster, owner}, f)
	// UTC rollups cannot distinguish the two local dates on either side of midnight.
	statement := "SELECT ended-ended%86400," + queueExpr + ",COUNT(*)" + where + " GROUP BY 1,2"
	if buckets.location != time.UTC {
		statement = "SELECT ended," + queueExpr + ",1" + where
	}
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var day, count int64
		var queue string
		if err := rows.Scan(&day, &queue, &count); err != nil {
			rows.Close()
			return err
		}
		buckets.bucket(day, queue).Jobs += count
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if buckets.location == time.UTC && buckets.analysis == nil && f.query == "" && f.node == "" && len(f.nodes) == 0 && f.result == "" {
		err = buckets.daily(ctx, tx, a.cluster, owner, f)
	} else {
		err = a.filteredUsage(ctx, tx, buckets, owner, f)
	}
	if err != nil {
		return err
	}
	return nil
}
