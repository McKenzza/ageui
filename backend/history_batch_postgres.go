package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/lib/pq"
)

// One row per job key, even when a batch spans retries or array tasks.
// Parallel arrays keep the parameter count fixed and require no temp tables.
const batchKeys = `unnest($3::text[],$4::bigint[],$5::bigint[],$6::bigint[])
 AS b(owner_name,job_id,submitted,ended)`

const expireBatch = `UPDATE ageui_history_job j SET valid_until=$2
 FROM ` + batchKeys + `
 WHERE j.cluster=$1 AND j.owner_name=b.owner_name AND j.job_id=b.job_id
 AND j.submitted=b.submitted AND j.valid_until IS NULL AND j.ended<=b.ended`

const expirePartitionedBatch = `UPDATE ageui_history_job j SET valid_until=$2
 FROM ` + batchKeys + `
 JOIN ageui_history_job_head h USING (owner_name,job_id,submitted)
 WHERE h.cluster=$1 AND h.ended<=b.ended
 AND j.cluster=h.cluster AND j.owner_name=h.owner_name AND j.job_id=h.job_id
 AND j.submitted=h.submitted AND j.ended=h.ended AND j.valid_until IS NULL`

const batchRows = `WITH incoming AS (
 SELECT * FROM unnest($3::text[],$4::bigint[],$5::bigint[],$6::bigint[],
  $7::text[],$8::text[],$9::text[],$10::boolean[],string_to_array($11::text,chr(10)))
 AS b(owner_name,job_id,submitted,ended,name_search,queue_search,node_search,failed,payload)
)`

const insertRows = `
INSERT INTO ageui_history_job
 (cluster,owner_name,job_id,submitted,ended,version_at,name_search,queue_search,node_search,failed,payload)
 SELECT $1,owner_name,job_id,submitted,ended,$2,name_search,queue_search,node_search,failed,payload
 FROM incoming`

const insertBatch = batchRows + insertRows + `
 ON CONFLICT(cluster,owner_name,job_id,submitted) WHERE valid_until IS NULL DO NOTHING`

// A late arrival may extend the lower bound without replacing the latest
// version. Join on ended as well as the key to discard those older versions.
const insertPartitionedBatch = batchRows + `, heads AS (
 INSERT INTO ageui_history_job_head AS head(cluster,owner_name,job_id,submitted,ended,first_ended)
 SELECT $1,* FROM unnest($3::text[],$4::bigint[],$5::bigint[],$6::bigint[],$12::bigint[])
 ON CONFLICT(cluster,owner_name,job_id,submitted) DO UPDATE SET
   ended=GREATEST(head.ended,excluded.ended),first_ended=LEAST(head.first_ended,excluded.first_ended)
 RETURNING owner_name,job_id,submitted,ended
)` + insertRows + ` JOIN heads USING(owner_name,job_id,submitted,ended)`

func (a *historyArchive) writePostgresSummaries(ctx context.Context, tx *sql.Tx, next int64, jobs map[archiveJobKey]archiveJobSpan, days map[archiveDailyKey]archiveDailyTotal) error {
	if len(jobs) == 0 {
		return nil
	}
	n := len(jobs)
	owners := make(pq.StringArray, n)
	names := make(pq.StringArray, n)
	queues := make(pq.StringArray, n)
	nodes := make(pq.StringArray, n)
	// Encoder escapes embedded newlines. Send one JSON object per line to
	// avoid quoting and copying each JSON string again as a PostgreSQL array.
	var payloads strings.Builder
	payloads.Grow(256 * n)
	encoder := json.NewEncoder(&payloads)
	ids := make(pq.Int64Array, n)
	submitted := make(pq.Int64Array, n)
	ended := make(pq.Int64Array, n)
	first := make(pq.Int64Array, n)
	failed := make(pq.BoolArray, n)
	i := 0
	for key, span := range jobs {
		job := span.latest
		if err := encoder.Encode(job); err != nil {
			return err
		}
		owners[i], ids[i], submitted[i], ended[i], first[i] = key.owner, job.ID, job.Submitted, job.Ended, span.firstEnded
		names[i], queues[i], nodes[i] = strings.ToLower(job.Name), strings.ToLower(job.Queue), strings.ToLower(job.Node)
		failed[i] = job.Failed != 0 || job.ExitStatus != 0
		i++
	}
	expire, insert := expireBatch, insertBatch
	args := []any{a.cluster, next, owners, ids, submitted, ended, names, queues, nodes, failed, strings.TrimSuffix(payloads.String(), "\n")}
	if a.months != nil {
		expire, insert = expirePartitionedBatch, insertPartitionedBatch
		args = append(args, first)
	}
	// Expire before inserting to release the partial unique index entries.
	// A retry can move the latest job to a different hour or month.
	expire = "WITH expired AS (" + expire + ` RETURNING j.ended)
 INSERT INTO ageui_history_pending(cluster,hour_start,revision)
 SELECT DISTINCT $1,ended-ended%3600,$2 FROM expired
 ON CONFLICT(cluster,hour_start) DO UPDATE SET revision=excluded.revision`
	if _, err := tx.ExecContext(ctx, expire, args[:6]...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, insert, args...); err != nil {
		return err
	}

	n = len(days)
	users := make(pq.StringArray, n)
	dayQueues := make(pq.StringArray, n)
	starts := make(pq.Int64Array, n)
	counts := make(pq.Int64Array, n)
	runtimes := make([]*float64, n)
	cpus := make([]*float64, n)
	i = 0
	for key, total := range days {
		users[i], dayQueues[i], starts[i] = key.owner, key.queue, key.day
		counts[i], runtimes[i], cpus[i] = total.count, total.runtime, total.cpu
		i++
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ageui_history_daily
 (cluster,owner_name,day_start,queue_name,executions,runtime_seconds,cpu_seconds)
 SELECT $1,* FROM unnest($2::text[],$3::bigint[],$4::text[],$5::bigint[],$6::float8[],$7::float8[])`+dailyUpsert,
		a.cluster, users, starts, dayQueues, counts, pq.Array(runtimes), pq.Array(cpus))
	return err
}
