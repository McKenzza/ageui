# Startup configuration

[Documentation](README.md) · [На русском](../ru/configuration.md)

Configure the services with command-line flags or environment variables. Flags take precedence. For example, `--use-tls=false` disables TLS when `AGEUI_USETLS=true`. Run either binary with `--help` to list its flags.

## Backend

LDAP is the default. Choose `AGEUI_AUTH_MODE=oidc` or `both` for SSO. [Keycloak and authentik setup](oidc.md).

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_LDAP_URI` | `--ldap-uri` | `ldap`, `both` | `ldap://ldap.example.org` | Directory endpoint. `ldaps://` requires TLS to be enabled. |
| `AGEUI_LDAP_USER_DN` | `--ldap-user-dn` | `ldap`, `both` | `uid={username},ou=People,dc=example,dc=org` | DN template. The backend substitutes the submitted username for `{username}` and binds as that user. |
| `AGEUI_LDAP_CA_FILE` | `--ldap-ca-file` | No | `/path/to/ldap-ca.pem` | PEM file for the trusted LDAP certificate authority. Defaults to the system trust store. |
| `AGEUI_LOGIN_ATTEMPTS_PER_IP` | `--login-attempts-per-ip` | No | `10` | Login attempts per IP per minute, including successful ones. |
| `AGEUI_LOGIN_FAILURES_PER_USER` | `--login-failures-per-user` | No | `5` | Failed sign-ins per username per minute across all addresses. |
| `AGEUI_LDAP_MAX_CONCURRENT` | `--ldap-max-concurrent` | No | `20` | Concurrent LDAP authentications per backend process. |
| `AGEUI_LOGIN_TRUSTED_PROXIES` | `--login-trusted-proxies` | No | `127.0.0.1,::1` | Comma-separated trusted frontend IPs. An empty value disables trust in the forwarded header. |
| `AGEUI_API_PER_IP` | `--api-per-ip` | No | `600` | API requests per IP per minute. |
| `AGEUI_API_PER_USER` | `--api-per-user` | No | `300` | API requests per user per minute. |
| `AGEUI_HISTORY_PER_USER` | `--history-per-user` | No | `60` | History requests per user per minute including counts and details. |
| `AGEUI_REPORTS_PER_USER` | `--reports-per-user` | No | `10` | Reports per user per minute. |
| `AGEUI_HISTORY_MAX_CONCURRENT` | `--history-max-concurrent` | No | `4` | Interactive PostgreSQL history requests. Shared history and report limit on SQLite. |
| `AGEUI_HISTORY_STATS_MAX_CONCURRENT` | `--history-stats-max-concurrent` | No | `3` | Concurrent PostgreSQL history statistics requests. |
| `AGEUI_HISTORY_STATS_TIMEOUT` | `--history-stats-timeout` | No | `15s` | PostgreSQL history statistics timeout. |
| `AGEUI_HISTORY_REPLICA_RETRY_INTERVAL` | `--history-replica-retry-interval` | No | `30s` | Interval between background checks of a paused standby pool. Must be positive. |
| `AGEUI_REPORT_MAX_CONCURRENT` | `--report-max-concurrent` | No | `2` | Concurrent PostgreSQL reports. |
| `AGEUI_DB_REPORT_DSN` | `--db-report-dsn` | No | — | Physical PostgreSQL standby DSN for reports. |
| `AGEUI_DB_REPORT_DSN_FILE` | `--db-report-dsn-file` | No | — | File containing the standby DSN. |
| `AGEUI_DB_HISTORY_READ_DSN` | `--db-history-read-dsn` | No | — | Physical PostgreSQL standby DSN for history reads. |
| `AGEUI_DB_HISTORY_READ_DSN_FILE` | `--db-history-read-dsn-file` | No | — | File containing the history read standby DSN. |
| `AGEUI_HISTORY_READ_MODE` | `--history-read-mode` | No | See below | `primary` or `prefer-replica` for history reads. |
| `AGEUI_GRID_MAX_CONCURRENT` | `--grid-max-concurrent` | No | `10` | Concurrent Grid Engine commands. |
| `AGEUI_HISTORY_TIMEOUT` | `--history-timeout` | No | `15s` | History read timeout. |
| `AGEUI_REPORT_TIMEOUT` | `--report-timeout` | No | `15s` | Report timeout. |
| `AGEUI_BACKEND_TLS_CERT_FILE` | `--tls-cert-file` | No | `—` | Backend HTTPS certificate chain in PEM format. |
| `AGEUI_BACKEND_TLS_KEY_FILE` | `--tls-key-file` | No | `—` | Backend HTTPS private key in PEM format. |
| `AGEUI_USETLS` | `--use-tls` | No | `true` | Defaults to `true`. With TLS enabled, `ldap://` uses StartTLS and `ldaps://` establishes TLS immediately. |
| `AGEUI_LOG_LEVEL` | `--log-level` | No | `INFO` | Minimum level for JSON logs. Accepts `DEBUG`, `INFO`, `WARN`, and `ERROR`. |
| `AGEUI_BACKEND_LISTEN` | `--listen` | No | `127.0.0.1:8001` | API listen address. |
| `AGEUI_ACCESS_URL` | `--access-url` | When the public URL differs from the default | `https://ageui.example.org` | Public origin without a trailing slash. Used to check the `Origin` header and set `Secure` on HTTPS session cookies. Defaults to `http://127.0.0.1:8000`. |
| `AGEUI_SESSION_TTL` | `--session-ttl` | No | `24h` | Session lifetime measured from sign-in, such as `8h` or `72h`. Minimum `1s`. The flag overrides the variable. |
| — | `--accounting-tail-bytes` | No | `33554432` | History block size for older records. Defaults to 32 MiB, range 4–512 MiB. |
| `AGEUI_AUDIT_DAYS` | `--audit-days` | No | `90` | Audit retention in days (1–36500). |
| `AGEUI_ADMIN_ACTIONS` | `--admin-actions` | No | `false` | Enable read-only administrative checks. |
| `AGEUI_ADMIN_JOB_ACTIONS` | `--admin-job-actions` | No | `false` | Allow holds, suspension, resumption, rescheduling, cancellation and priority changes for other users’ jobs. Requires `--admin-actions` and `--jobs-visibility=all`. |
| `AGEUI_ADMIN_GRID_ROLE_ACTIONS` | `--admin-grid-role-actions` | No | `false` | Allow Grid Engine manager and operator changes. Requires `--admin-actions` and PostgreSQL. |
| `AGEUI_ADMIN_QUEUE_ACTIONS` | `--admin-queue-actions` | No | `false` | Allow queue instance changes including suspension, resumption and clearing errors. Requires `--admin-actions`. |
| `SGE_ROOT` | `--sge-root` | Local only | `/opt/gridengine` | Absolute installation path. In remote mode the agent supplies it. |
| `AGEUI_GRIDENGINE_MODE` | `--gridengine-mode` | No | `local` | Use `local` or `remote`. See [Grid Engine agent](agent.md). |
| `AGEUI_AGENT_URL` | `--agent-url` | Remote only | `https://agent.example.org:9443` | Choose this origin or the list below. |
| `AGEUI_AGENT_URLS` | `--agent-urls` | Remote only | — | Ordered comma-separated HTTPS origins, up to eight. See [agent failover](agent.md#agent-failover). |
| `AGEUI_AGENT_CA` | `--agent-ca` | Remote only | — | Agent CA PEM file. |
| `AGEUI_AGENT_CERT` | `--agent-cert` | Remote only | — | Backend client certificate PEM file. |
| `AGEUI_AGENT_KEY` | `--agent-key` | Remote only | — | Backend client private key PEM file. |
| `SGE_CELL` | `--sge-cell` | No | `default` | Grid Engine cell name. When unset, `qstat` uses the `default` cell. |
| `AGEUI_NODE_EXTRA_COMPLEXES` | `--node-extra-complexes` | No | `gpu,gpu_model,versionOS` | Comma-separated Grid Engine resource names. No extra resources are requested by default. An empty flag value clears the environment setting. |

### Job visibility

Use `-jobs-visibility all` or `AGEUI_JOBS_VISIBILITY=all` to let signed-in users switch between **My jobs** and **All jobs** independently in the active list and history. The default is `own`. Other users’ rows are read-only by default. Job cards, reports and global search remain personal.

To enable **Jobs → All jobs → Actions** for operators and managers, restart all API instances with `--admin-actions --admin-job-actions --jobs-visibility=all` and deploy the rebuilt frontend. The built-in `jobs.manage.all` grant requires current Grid Engine membership, `jobs.read.all`, `admin.open`, `nodes.read` and `queues.read`. An AgeUI administrator assignment alone is insufficient. The service account needs `qstat -s ho`, `qhold -h o` and `qrls -h o`. Select a waiting job with a known submission time, verify the owner and job in the preview, and confirm. Releasing an operator hold leaves user and system holds in place. Personal actions still use the owner endpoint.

The same opt-in also enables **Suspend job** and **Resume job** for individual jobs with a known start time and queue instance. Before upgrading, check that the service account may run `qmod -sj ID` and `qmod -usj ID`. The preview identifies the run and its full host name. Suspension keeps allocated slots. Resume is offered only for explicit job suspension. Queue suspension, load thresholds, transfers, deletion and ambiguous states block the action. The owner receives an action notification through the configured channels.

**Reschedule job** uses the same permissions for a running job. The service account needs permission to run `qmod -rj ID`. AgeUI never forces a restart. Grid Engine may reject the request. The current run may stop and unsaved progress may be lost. Check the jobs list after confirmation.

Under the same permissions, **Jobs → Actions → Change priority** opens the job card for another user's pending or held non-array job. AgeUI reads the assigned priority from `qstat -xml -j ID`. The scheduler computes the final priority separately. After confirmation the service account runs `qalter -p VALUE ID` and needs permission to change that job.

**Actions → Cancel job** for another user requires the same flags and permissions, SQLite or PostgreSQL, and a service account allowed to run `qdel ID`. Enter a reason and check the owner and job before confirming. The reason is visible to the owner and, when auditing is enabled, audit readers. Avoid secrets. The owner receives an inbox message even with routine action notifications disabled. Email follows the owner's action subscription. This does not change cancellation of your own jobs.

**Array tasks.** In **Jobs → Actions**, enter a number or range such as `1-9:2` (1, 3, 5, 7 and 9). Start from a row in the selection. **Entire array** includes other rows, even those hidden by filters. Owners can hold, release or cancel tasks. Operators can also suspend, resume and reschedule eligible tasks. Every selected task must support the action. If hold types differ within a row, AgeUI hides ambiguous hold controls. Review the selection and the operator preview count before confirming. For a subset the service account uses `qhold`, `qrls` or `qmod` with `ID.range`, and `qdel ID -t range`. Check that your Grid Engine version supports these selectors before enabling actions. If a command fails, refresh the list before trying again because some tasks may have changed.

**Bulk job actions.** With the same job permissions and flags, SQLite or PostgreSQL and a positive audit retention period, open **Jobs → All jobs**. In the Actions column select 2–64 other users’ jobs across pages. Changing filters removes hidden selections. Select at most one row per array, with a single task or range. Choose **Bulk actions** to hold, release, suspend, resume, reschedule or cancel. Priority editing stays in the job card. Review each target and the ready count. Cancellation sends the same reason to every affected owner. A changed preview requires a fresh confirmation.

The API that accepts the batch processes ready jobs sequentially for up to five minutes. It shares the administrative lock with node batches and locks and rechecks each job and the operator’s permissions before execution. Closing the dialog does not stop the work. The dialog shows only the current report. With `admin.audit.read`, find your last 20 job reports within audit retention under **Administration → Audit log → Batch history → Jobs**. If execution is interrupted, unresolved outcomes become unknown after the deadline. Check job states before retrying. AgeUI never automatically repeats a command.

With an archive, the background importer creates indexes for cluster history by end time and job ID. Allow extra disk space and time on the first run. The accounting tail is available while it builds.

### Login limits

The table shows the defaults. All three limits must be positive integers. Counters are local to each backend process and reset on restart. The fixed one-minute windows start at the first admitted attempt per IP and first credential failure per username. Only the counter key ignores case and surrounding whitespace. LDAP connection failures do not count as invalid credentials. In-flight checks temporarily reserve username capacity. When a limit is reached, the backend immediately returns `429` with `Retry-After` in seconds. Existing sessions remain active.

The backend accepts a single IP in `X-Forwarded-For` only from a trusted peer. For a separate frontend host, specify its actual source address, for example `--login-trusted-proxies=192.0.2.10`. Only trust proxies that replace incoming headers. The AgeUI frontend forwards its immediate peer address. Clients behind shared NAT or another proxy in front of AgeUI may share an IP limit.

### Job history storage

The backend selects storage at startup. The `--metrics-write` flag controls metrics independently.

- **PostgreSQL.** Setting `--db-driver=postgres` or `AGEUI_DB_DRIVER=postgres` automatically starts history import. Set `AGEUI_DB_POSTGRES_DSN_FILE` and a stable `AGEUI_METRICS_CLUSTER_ID`. The backend ignores `--history-archive-dir` and `AGEUI_HISTORY_ARCHIVE_DIR`. Completed execution records, including commands and paths, are stored in `ageui_history_execution.raw_record` (BYTEA). Each batch commits records, indexes, summaries and the checkpoint together. Job details and reports read from the database. Restrict access to the database and backups.
- **Local archive.** With `--db-driver=none` or `sqlite`, set a writable directory using `--history-archive-dir` or `AGEUI_HISTORY_ARCHIVE_DIR`. Back up the entire directory, including `history.sqlite` and GZIP blocks grouped by UTC completion month. An older index from the metrics SQLite database is copied along with its checkpoint. Without a directory, only the file tail is available.

The importer reads `accounting` without modifying it. The first background pass starts at the beginning, then checks for appended records every minute. History uses the file tail while the footer shows progress. Active `qstat` snapshots are stored separately. Run one importer per source. The source must be append-only. Import stops on detected truncation or changes at the checkpoint. The [agent journal](agent.md#accounting-journal) preserves logical offsets across source file rotations.

**Moving to PostgreSQL.** Stop the previous importer, take backups and verify that the complete original `accounting` file is available. A new database imports from that file, leaving SQLite and GZIP files untouched. For existing PostgreSQL indexes the backend adds a column and fills missing records from their original offsets in the background. Restarts skip committed batches. Keep the source path and cluster ID unchanged. Allow schema changes and space for full records, indexes and WAL. To roll back, restore the previous database backup together with its archive.

#### Monthly PostgreSQL partitions

For a new database the backend creates `ageui_history_job_YYYY_MM` and `ageui_history_execution_YYYY_MM` partitions by UTC completion month, including the first second and excluding the start of the next month. The importer creates tables as records arrive, including late arrivals. It needs table ownership and `CREATE` on the schema. The shared `ageui_history_job_head` index tracks the first and latest completions by cluster, owner, job ID and submission time. History shows the latest job version and retains older versions for open snapshots. Partitions are never dropped automatically.

**Upgrading an existing unpartitioned database.** The backend logs `history_unpartitioned` and continues to use the old layout until you migrate. Plan a maintenance window. The script exclusively locks both tables while copying every cluster in the schema. Allow additional space for a full copy, indexes, temporary files and WAL.

1. Back up the database and stop every backend using this schema. To roll back a completed migration, restore the backup and the previous backend version.
2. Select the target database via `PGDATABASE`, `PGHOST` and `PGUSER`. Verify `search_path`. From the repository root, run the following command as the backend role that owns the tables.

```sh
psql -X -v ON_ERROR_STOP=1 -1 -f backend/migrations/history_partitions.sql
```

Any error rolls back the transaction. The script checks current jobs against the latest execution times and retains the original tables with the `_legacy` suffix. Import checkpoints and daily totals remain in place. Rerunning the script after a successful conversion skips migration.

3. Before restarting the backends, compare the counts for each pair of tables and check the partition list. Counting large tables may take time.

```sql
SELECT (SELECT count(*) FROM ageui_history_job_legacy) AS jobs_before,
       (SELECT count(*) FROM ageui_history_job) AS jobs_after,
       (SELECT count(*) FROM ageui_history_execution_legacy) AS executions_before,
       (SELECT count(*) FROM ageui_history_execution) AS executions_after;

SELECT relid::regclass
FROM pg_partition_tree('ageui_history_execution')
WHERE isleaf ORDER BY 1;
```

4. Start the updated backends and verify history, job details and reports. The legacy tables no longer receive writes. If upgrading a GZIP index, keep the original `accounting` file available for the raw record backfill.

#### PostgreSQL history connection pools

Each backend can open up to 11 primary connections for history by default. Budget separately for other AgeUI subsystems and backend instances.

| Pool | Limit | Purpose |
| --- | ---: | --- |
| `history` | 4 | Cursor pages, search and job cards |
| `history_stats` | 3 | Counts, charts, filter options and pages with totals |
| `history_reports` | 2 | Data version checks and primary reports |
| `history_workers` | 2 | Imports, rollups and active job snapshots |
| `history_replica` | 2 | Optional standby only, sized by `--report-max-concurrent` |
| `history_replica_pages` | 4 | History pages, cards and search, sized by `--history-max-concurrent` |
| `history_replica_stats` | 3 | Optional statistics standby, sized by `--history-stats-max-concurrent` |

Each of the three API request classes has a separate concurrency limit. Excess requests return HTTP 429 with `Retry-After`. Per-user minute quotas still apply.

For reports, optionally configure a standby DSN pointing to a physical replica of the same database with the same schema and read access to history tables. A command-line option overrides both environment variables. To use a DSN file, set the following variable.

```sh
export AGEUI_DB_REPORT_DSN_FILE=/run/secrets/ageui-report-dsn
```

On a cache miss the backend checks recovery status, WAL replay position and the import checkpoint. The probe uses up to one second of the report timeout. On lag, unavailability or a standby read error, the backend retries on the primary within the remaining time. Imports and cache version checks always use the primary.

#### Reading history from a standby

History reads use the primary by default. Existing report standby settings continue to affect reports only. To reuse that standby for history reads, add the following on each backend:

```sh
export AGEUI_HISTORY_READ_MODE=prefer-replica
```

For a dedicated physical standby of the same database, set either `AGEUI_DB_HISTORY_READ_DSN_FILE=/run/secrets/ageui-history-read-dsn` or `AGEUI_DB_HISTORY_READ_DSN`. This DSN takes precedence over the report DSN and enables history reads on the standby. Set `primary` to disable history routing while keeping report settings. Explicit `prefer-replica` requires at least one of the two DSNs. Restart the backend after changes.

The standby handles personal and cluster history pages, job and page counts, outcomes, charts, filter options and calendar years. The primary determines the history snapshot. Separate pools for interactive reads, statistics and reports allow up to nine standby connections per backend by default when all three use the same server.

History pages, global search for completed jobs and job details share the `history_replica_pages` pool. Global search remains restricted to the signed-in owner even when all jobs are visible in lists. Shared links keep their existing access checks. Only the completed job data is read from the standby. All executions for one card use the same connection and snapshot. If the standby interrupts a read, the backend rebuilds the entire card on the primary.

Before loading a page, searching history or reading uncached details or statistics, the backend checks recovery status, WAL replay, archive ID and import checkpoint on the same connection used for the standby read. The check takes up to one second. The whole standby attempt including the check gets up to two thirds of the remaining budget, bounded by `--history-timeout` for interactive reads or `--history-stats-timeout` for statistics.

On lag or error the backend discards partial results and retries once on the primary within the remaining time. Cursor navigation, jumps by page number and last-page requests retain the original snapshot, sorting and filters. Refresh the list to include new jobs.

Reports also use up to two thirds of the remaining request time within `--report-timeout` for the standby attempt. Cancellation and analysis size limits do not trigger retries.

If the pool is busy or replay lags, the next request checks the standby again. After connection loss, reads for the affected pool go straight to the primary. A background probe runs every 30 seconds by default until WAL replay and the import checkpoint are current. Standby reads then resume automatically. Each API instance manages its page, statistics and report pools independently. The primary must remain available.

#### PostgreSQL history maintenance

AgeUI upgrades the schema at startup without reimporting history. The connection role needs permission to alter the schema, create partitions and run `ANALYZE` on history tables.

The background worker (only the leader in HA) checks partitions for the current UTC month and the next two months at startup and daily thereafter. The importer still creates missing partitions on demand.

AgeUI runs `ANALYZE` after the first nonempty import and separately updates rollup statistics once recalculation finishes. It repeats after 24 hours with at least 1 GiB of new accounting data or after seven days with any growth. Failed analyses retry after one hour. AgeUI retains old partitions. Keep autovacuum enabled.

#### History cache

Each backend retains up to 512 results in memory, with a combined response buffer limit of 32 MiB per process. Errors and responses larger than 2 MiB are not stored. The least recently used results are evicted first. The limit excludes memory used by active requests. No Redis installation is required.

| Data | Lifetime |
| --- | --- |
| History counts | 1 minute |
| History charts and filter options | 5 minutes |
| Completed job cards | 15 minutes |
| Report results | 10 minutes |
| Basic monthly PostgreSQL reports covering complete past months with published rollups | 24 hours |

The cache covers indexed history. Each backend checks the database snapshot before reuse. Personal cache keys include the owner. Concurrent requests for identical data on the same backend share one calculation. Cancelling the last waiter stops that calculation.

Closed months use the report time zone and the revisions of all overlapping UTC months. A new execution or retry marks affected hours for recalculation. While they are pending the backend bypasses long-lived entries for the affected range. Detailed analytics and job, node or outcome filters use the ordinary report lifetime. Restarting clears the local cache.

#### PostgreSQL history rollups

After initial import the active backend builds rollups by owner, queue and node. For existing databases it reads the stored executions from PostgreSQL once. No new import of `accounting` is required. The initial build increases disk and network load on large installations. The worker creates BRIN indexes on completion time to find changed intervals. Index creation can delay history writes.

The `ageui_history_rollup` table contains 15-minute, daily and monthly UTC buckets. Quarter hours support local date boundaries. Each transaction processes changes within one UTC day. Retries invalidate both the previous and the new completion hours. The query below shows pending hours. During initial queue population `seeded` is false.

```sql
SELECT s.cluster, s.seeded, s.tracked, count(p.hour_start) AS pending_hours
FROM ageui_history_rollup_state s
LEFT JOIN ageui_history_pending p USING (cluster)
GROUP BY s.cluster, s.seeded, s.tracked;
```

#### PostgreSQL history indexes

With `-jobs-visibility all`, the background importer creates the partial index `ageui_history_cluster_failed_id` for failed jobs ordered by ID. The first run after upgrading scans existing rows and can delay import. There is no need to reimport accounting.

Optional indexes consume disk space and increase write costs. Choose a script based on `EXPLAIN (ANALYZE, BUFFERS)` on your data.

- `history_filter_indexes.sql` adds B-tree indexes for exact queue and node selections ordered by ID in cluster history.
- `history_search_indexes.sql` adds GIN indexes for job name and ID substrings in `q`. One- or two-character terms may see little benefit. Ask your DBA to install the `pg_trgm` extension in the target database and ensure it is visible on the search path.

Run the selected command from the repository root after partition migration and initial import. Verify the connection and schema. Stop importers during index creation because the scripts block writes to the jobs table. Future partitions inherit the indexes automatically.

```sh
psql -X -v ON_ERROR_STOP=1 -1 -f backend/migrations/history_filter_indexes.sql
psql -X -v ON_ERROR_STOP=1 -1 -f backend/migrations/history_search_indexes.sql
```

### Metrics storage

The backend can store queue and node metrics in SQLite or PostgreSQL. Storage is disabled by default.

#### Common settings

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_HA_ENABLE` | `--ha-enable` | No | `false` | Shared sessions and leader election with PostgreSQL 14+. |
| `AGEUI_DB_DRIVER` | `--db-driver` | No | `sqlite` | Database for metrics and job sharing. Accepts `none` (default), `sqlite`, or `postgres`. |
| `AGEUI_METRICS_WRITE` | `--metrics-write` | No | `true` | Enables schema creation, collection and retention cleanup on this replica. Defaults to `false`. |
| `AGEUI_METRICS_RETENTION` | `--metrics-retention` | No | `720h` | Retention period on the writer. Defaults to 30 days. Minimum `1m`. |
| `AGEUI_METRICS_CLUSTER_ID` | `--metrics-cluster-id` | No | `production-ge` | Stable identifier that partitions metrics and job links. Defaults to the Grid Engine cell. Use a distinct identifier for each cluster sharing a database. |

#### SQLite

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_DB_SQLITE_PATH` | `--db-sqlite-path` | For SQLite | `/var/lib/ageui/metrics.sqlite` | Database file. Its parent directory must already exist. |

For one backend replica, use a persistent local volume with a directory writable by the backend account

```sh
./bin/ageui-backend --db-driver=sqlite --db-sqlite-path=/var/lib/ageui/metrics.sqlite --metrics-write
```

#### PostgreSQL

**With HA disabled.** For several replicas, point all backends for the same cluster to a shared PostgreSQL database and set the same cluster ID. Enable writes on one backend. The writer creates the tables and indexes. Reader roles need `SELECT` on both `ageui_metric_samples` and `ageui_metric_rollups`. Start the upgraded writer before upgrading the readers so it can create the new table. The other replicas continue their own live polls.

The backend checks for a DSN flag first, then a DSN environment variable, then the individual connection variables. Use either a direct DSN or a DSN file at a given precedence level. For deployments that mount credentials as secrets, pass the path to the DSN file.

##### DSN and DSN file

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_DB_POSTGRES_DSN` | `--db-postgres-dsn` | No | `postgres://ageui@db.example.org/ageui?sslmode=verify-full` | PostgreSQL URI or keyword/value connection string. |
| `AGEUI_DB_POSTGRES_DSN_FILE` | `--db-postgres-dsn-file` | No | `/run/secrets/ageui-postgres-dsn` | File containing the connection string. |

Pass a connection string such as `host=db.example.org port=5432 dbname=ageui user=ageui password=… sslmode=verify-full` directly or save it in a file.

```sh
./bin/ageui-backend --db-driver=postgres --db-postgres-dsn-file=/run/secrets/ageui-postgres-dsn \
  --metrics-cluster-id=production-ge --metrics-write
```

##### Individual environment variables

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_DB_POSTGRES_HOST` | — | Without a DSN | `db.example.org` | PostgreSQL server hostname, IP address or Unix socket directory. |
| `AGEUI_DB_POSTGRES_PORT` | — | No | `5432` | PostgreSQL port. Defaults to `5432`. |
| `AGEUI_DB_POSTGRES_DBNAME` | — | Without a DSN | `ageui` | Name of the existing database. |
| `AGEUI_DB_POSTGRES_USER` | — | Without a DSN | `ageui` | Database user. |
| `AGEUI_DB_POSTGRES_PASSWORD` | — | If required by PostgreSQL | — | Password for the database user. |
| `AGEUI_DB_POSTGRES_SSLMODE` | — | No | `verify-full` | TLS mode when using individual variables. Defaults to `require`. |

```sh
export AGEUI_DB_DRIVER=postgres
export AGEUI_DB_POSTGRES_HOST=db.example.org
export AGEUI_DB_POSTGRES_PORT=5432
export AGEUI_DB_POSTGRES_DBNAME=ageui
export AGEUI_DB_POSTGRES_USER=ageui
export AGEUI_DB_POSTGRES_SSLMODE=verify-full
# Set AGEUI_DB_POSTGRES_PASSWORD through your secret manager if required.
./bin/ageui-backend --metrics-cluster-id=production-ge --metrics-write
```

#### Collection and retention

The writer records the first successful shared poll per queue or node per UTC minute. Minute samples cover the latest 24 hours. Each complete five-minute UTC interval older than that is moved to the rollup table, with averages, the latest observed state, the number of measurements and peak percentages for the three utilization charts. An interval with no successful measurements stays a gap. Existing data compacts in batches after the upgraded writer starts. Expired samples are deleted at startup and once per hour. If the database is unavailable, the live views keep working and the writer tries again on the next poll. [Metrics history API](api.md#metrics-history)

For retention longer than one day, estimate up to 1,440 minute samples per object for the latest day and 288 rollups per object per older day. Multiplying by the number of queues and nodes gives the row count. The byte size depends on the fields included in each sample and rollup. SQLite reuses freed pages, so the file may retain its size after compaction.

#### Job sharing

Choose **Start tab** in your profile to open a specific view on launch and reload. The default restores the last view in the browser session and opens Jobs in a new session. Direct node and queue links take priority. Without a database, the browser stores this preference.

The `ageui_profiles`, `ageui_density` and `ageui_start_tabs` tables store time zone, compact mode and start tab preferences respectively, per cluster and user. Initial setup requires table creation privileges. API replicas need `SELECT`, `INSERT` and `UPDATE`. Set the backend’s local time zone to match Grid Engine for qstat timestamps without an offset.

Overview blocks and mobile tabs are stored per cluster and user in `ageui_layouts`. Grant the same permissions as for `ageui_start_tabs`. Without a database these settings are stored in the browser.

Pinned nodes and queues use `ageui_favorites`. Initial setup requires table creation privileges. API replicas need `SELECT`, `INSERT` and `DELETE` on this table.

AgeUI creates `ageui_filter_sets` for named filters on first access. API replicas need `SELECT`, `INSERT` and `UPDATE` on this table.

Selecting SQLite or PostgreSQL also enables the **Share job** section in active and completed job cards. Sharing works independently of `AGEUI_METRICS_WRITE`. The backend stores links in `ageui_job_shares` and scopes them by `AGEUI_METRICS_CLUSTER_ID`. A link expires 24 hours after creation. The backend deletes expired rows at startup and once per minute while it is running.

For PostgreSQL, the first backend to initialize sharing needs permission to create the table and index. Other backend roles serving links need `SELECT`, `INSERT`, `UPDATE`, and `DELETE` on `ageui_job_shares`. The permissions on the metrics tables can remain read-only on the metrics reader replicas. [Job sharing API](api.md#job-sharing)

## Security logging

The backend writes security events to its JSON log. Use `AGEUI_LOG_LEVEL=INFO` or `DEBUG` to see all events below. Match `request_id` to `http_request` for the method, path and HTTP status. The `username` field identifies the authenticated session user. Failed sign-ins omit the submitted login name. The `client_ip` field follows the rate limiter's trusted proxy rules.

| Event | Meaning |
|---|---|
| `ldap_login` | Sign-in result. For `rate_limited`, `scope` identifies `ip`, `account`, `account_pending`, `ldap_concurrency` or `capacity`. |
| `session_logout` | Sign-out. The `active` flag indicates whether the session was valid. |
| `csrf_rejected` | Missing or mismatched Origin header. |
| `api_rate_limited` | Limit scope of `ip`, `user`, `history`, `reports`, `history_concurrency`, `history_stats_concurrency` or `report_concurrency`. The `retry_after` field is in seconds. |
| `history_timeout` | History or report deadline exceeded. |
| `job_access` | Details, history or link creation unavailable for the requested `job_id`. A `not_visible` result alone does not establish that another user owns the job. |
| `grid_engine_job_action` | Job action and result. |
| `job_share` | Link creation or revocation request. For revocation, `removed=true` means a row was deleted. |

Restrict log access and configure retention in your log collector. Logs include IP addresses, usernames and job IDs.

## Frontend

| Variable | Flag | Default | Purpose |
| --- | --- | --- | --- |
| `AGEUI_LOG_LEVEL` | `--log-level` | `INFO` | Minimum level for JSON logs. |
| `AGEUI_FRONTEND_LISTEN` | `--listen` | `127.0.0.1:8000` | Listen address in HTTP mode. |
| `AGEUI_BACKEND_CA_FILE` | `--backend-ca-file` | — | Trusted CA bundle in PEM format for an HTTPS backend. Defaults to system roots. |
| `AGEUI_BACKEND_URL` | `--backend-url` | `http://127.0.0.1:8001` | HTTP(S) API origin without a path. |
| `AGEUI_TLS_ENABLE` | `--tls-enable` | `false` | Serve the frontend over HTTPS instead of HTTP. |
| `AGEUI_HSTS_ENABLE` | `--hsts-enable` | `false` | Enable one year of HSTS for this host. Requires `--tls-enable`. If a reverse proxy terminates TLS, configure HSTS there. Enable only when HTTPS is permanently available. Disabling the flag does not clear policies cached by browsers. |
| `AGEUI_TLS_ADDRESS` | `--tls-address` | `:443` | Listen address in HTTPS mode. |
| `AGEUI_TLS_CERT_FILE` | `--tls-cert-file` | — | PEM file containing the server certificate and any intermediate certificates. Required in HTTPS mode. |
| `AGEUI_TLS_KEY_FILE` | `--tls-key-file` | — | PEM file containing the private key for the server certificate. Required in HTTPS mode. |
| `AGEUI_ACCESS_URL` | `--access-url` | — | Optional public origin for frontend validation and startup logs. Pass the same environment variable to the backend for sign-in. |

## Startup examples

LDAP connections use TLS by default. Provide a CA PEM file if the LDAP server certificate requires a custom CA. Explicitly disabling TLS for `ldap://` sends the LDAP bind password over the network unencrypted.

```sh
export AGEUI_LDAP_URI='ldap://ldap.example.org'
export AGEUI_LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
export SGE_ROOT='/path/to/SGE_ROOT'
# Set optional variables as needed:
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ACCESS_URL='https://ageui.example.org'
# export AGEUI_SESSION_TTL=8h
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

After building with Nix, use `./result/bin/ageui-backend`.

Example using flags and StartTLS:

```sh
./bin/ageui-backend --ldap-uri=ldap://ldap.example.org \
  --ldap-user-dn='uid={username},ou=People,dc=example,dc=org' \
  --use-tls --ldap-ca-file=/path/to/ldap-ca.pem --sge-root=/path/to/SGE_ROOT
```

The previous `LDAP_URI`, `LDAP_USER_DN`, and `LDAP_CA_FILE` variables now require the `AGEUI_` prefix. The corresponding flags are also available.

## Direct access by HTTPS

Set `AGEUI_ACCESS_URL=https://ageui.example.org` in the environment of **both** processes. Start the backend with the LDAP and Grid Engine settings above. Then start the frontend with a certificate for that hostname that the browser trusts.

```sh
export AGEUI_ACCESS_URL='https://ageui.example.org'
export AGEUI_TLS_ENABLE=true
export AGEUI_TLS_ADDRESS=':443'
export AGEUI_TLS_CERT_FILE='/path/to/fullchain.pem'
export AGEUI_TLS_KEY_FILE='/path/to/privkey.pem'
./bin/ageui-frontend
```

In HTTPS mode, the frontend opens only the HTTPS listener and continues to proxy API requests to `AGEUI_BACKEND_URL`. Frontend HTTPS and LDAP TLS are configured independently. The frontend process needs read access to both PEM files and permission to bind port 443. To use an alternate port such as 8443, set `AGEUI_TLS_ADDRESS=:8443` and include `:8443` in `AGEUI_ACCESS_URL` for both processes.

Both processes accept `--access-url`, which takes precedence over `AGEUI_ACCESS_URL`. When using flags, pass the same URL to each process.

## Direct access by HTTP

For a browser URL such as `http://192.0.2.10:8000`, set `AGEUI_ACCESS_URL=http://192.0.2.10:8000` on the backend. Run the frontend with `--listen=0.0.0.0:8000` or bind it to a specific local interface. The listening address and the browser origin serve different purposes.

Use HTTPS for access over untrusted networks. Direct HTTP sends login credentials and session cookies without transport encryption between the browser and the frontend. LDAP TLS is configured separately.

## Job refresh

In remote mode the [agent](agent.md) executes Grid Engine commands and reads spool files and accounting. The local execution instructions below apply to the agent host in that mode.

Set `--agent-id` or `AGEUI_AGENT_ID` on the agent for a stable identity across restarts. The default is the hostname. See [agent diagnostics](agent.md#agent-diagnostics) for the private mTLS probes.

The agent defaults to read-only. Set categories with `--allow-writes` and optionally restrict [actions and queues](agent.md) with `--allow-actions` and `--allow-queues`. These are CLI-only flags. Restart the agent.

Set `--collector-mode` or `AGEUI_COLLECTOR_MODE` on the agent to `passive` (default), `active`, `standby` or `coordinated`. See [background collection](agent.md#background-collection) for interval overrides and resource selection.

For [coordinated collection](agent.md#coordinated-collection) set the environment-only `AGEUI_COLLECTOR_POSTGRES_DSN` on all agents, provision the lease table and restart services. There is no default DSN. Buffer and journal settings apply to each candidate.

On active agents `AGEUI_METRIC_BUFFER_DIR` or `--metric-buffer-dir` sets the absolute directory for the [metric buffer](agent.md#metric-buffer). Disabled by default. Restart the agent and backend.

On active agents `AGEUI_ACCOUNTING_JOURNAL_DIR` or `--accounting-journal-dir` enables the [accounting journal](agent.md#accounting-journal) in an absolute directory. Default off. `AGEUI_ACCOUNTING_JOURNAL_MIB` or `--accounting-journal-mib` limits the SQLite file in MiB (32–8388608, default 65536). Flags override environment variables. Restart the agent after changes.

With snapshot version 1, the active agent sets the collection intervals for jobs, nodes, queues, groups, usage and roles. It also refreshes the resource catalog. The direct polling intervals below apply to local mode and agents without this capability. Restart the backend after changing the collector mode. Interactive job refresh and preflight checks for changes continue to use direct requests.

In local mode the backend detects the architecture with `$SGE_ROOT/util/arch` and runs `qstat -xml -u '*'` using the same system account as the backend process. That account needs access to the Grid Engine job list. Source `settings.sh` if needed to configure the qmaster port and Grid Engine libraries.

**With HA disabled.** The initial snapshot loads at startup. On failure or a 10-second timeout, the backend logs `grid_engine_check_failed` and exits. Each replica then refreshes one shared snapshot every 30 seconds. On transient failures, the API serves the last available result with a warning.

On desktop, the footer button refreshes active jobs or history. In History it fetches the latest records and returns to the first page with the selected page size. The settings menu contains the theme, language, and 1-, 2-, or 5-minute API polling interval. The browser remembers the setting, adds jitter, and pauses polling in hidden tabs. Manual refresh requests a new snapshot. The backend coalesces concurrent requests and runs `qstat` at least five seconds apart. The browser allows one manual click every 10 seconds.

## Queues and nodes

At startup, the backend reads cluster queue names from `cqueues` and execution hostnames from `exec_hosts` in the classic qmaster spool. It takes the spool path from `qmaster_spool_dir` in `$SGE_ROOT/$SGE_CELL/common/bootstrap` and defaults to `$SGE_ROOT/$SGE_CELL/spool/qmaster`. If queue files are unavailable, the My jobs filter uses queues found in the signed-in user's jobs. The Nodes view uses a live `qhost` snapshot and falls back to the configured names while waiting for the first successful poll.

At startup the backend runs `qconf -sc` once to select supported resources for node details, including per-NUMA memory, GPU count, CPU caches and Docker. If the catalog is unavailable, the backend uses its baseline list and the names supplied with `--node-extra-complexes`. Restart the backend after changing the resource catalog. Tile settings are preserved.

The backend refreshes one shared `qstat -g c` snapshot per minute. Queue utilization divides the used slots by the configured total, which can include slots unavailable for new jobs. Queues without counters or with zero total slots show no percentage. The browser polls roughly once per minute while the Queues view is visible.

## Profile role

Set `AGEUI_ADMIN_USERS=ivanov,petrov` or `--admin-users=ivanov,petrov` on the backend to assign the AgeUI Administrator role independently. The default list is empty. The flag takes precedence, including `--admin-users=` to clear the list. Separate case-sensitive logins with commas. Surrounding whitespace is ignored. Use 1–255 ASCII letters, digits, underscores, hyphens or dots. The first character cannot be a hyphen or dot. Invalid lists prevent startup.

Both LDAP and OIDC use the session login. Email is ignored. This setting works with any storage mode. In HA, configure the same list on all API instances and restart them after changes. Administrators see an additional “AgeUI · Administrator” badge and the Administration section. Grid Engine roles appear separately. Managers and operators retain access to the section. By default, the AgeUI role does not change Grid Engine privileges, job visibility or access to system notifications.

Each API instance reads the Grid Engine lists using `qconf -sm` and `qconf -so` at startup and every five minutes by default. Session usernames are matched exactly, including case. Manager takes precedence over operator. Accounts absent from both lists display User. Failed checks retry after one minute by default. With Grid Engine role editing enabled, both polling intervals are 30 seconds. Unconfirmed roles display Role unknown. Reload the page to fetch the latest profile.

By default, explicit Grid Engine role membership controls access to infrastructure notifications. Root privileges on administration hosts are excluded. Job control permissions remain unchanged.

### Audit log

**Profile → Administration** opens a dedicated page at `/?view=administration` with the shared AgeUI navigation. Access requires `admin.open`. Available sections depend on permissions and server settings. Shortcuts from node and queue details select the corresponding resource. Opening the page preserves the startup tab. Use the main menu or browser Back to leave.

In **Profile → Administration → Announcements**, an AgeUI administrator can save a draft, schedule publication in the profile time zone and preview recipients. SQLite or PostgreSQL is required. The leader checks the schedule every 15 seconds. Publication selects notification center users by Grid Engine role (user, operator or manager) or ownership of jobs assigned to selected queues. Publication waits for unavailable source snapshots. Global announcements also reach new users until expiry.

Critical announcements stay above page content until acknowledged or expired. All active announcements appear in the notification center. Administrators can review read and acknowledgement timestamps, export CSV and remind outstanding recipients. Editing creates a new revision with fresh recipients and receipts. Emails and reminders require SMTP and a user subscription in notification settings.

In **Profile → Administration → Audit log**, AgeUI administrators with `admin.audit.read` can review actions in the current cluster. Grid Engine operator or manager membership alone does not grant access. Date filters include both days in the profile time zone. Expand a row for details.

With `admin.audit.read`, the user card offers two shortcuts to the audit log. **Actions by user** filters by actor. **Actions on user accounts** filters by the selected login and limits results to account actions, excluding unrelated objects with the same name. Both shortcuts clear previous filters, including dates.

With `AGEUI_DB_DRIVER=sqlite` or `postgres`, startup creates the `ageui_audit` table and indexes and requires schema creation privileges. With `none`, events are not stored and the audit API returns 503. Queue changes require both administrative flags. Configure the same retention on all instances and restart them. The flag takes precedence. Invalid values prevent startup. Expired entries disappear from queries immediately. Cleanup runs at startup and hourly, on the leader in HA.

Each instance records the outcome of job control, node check and queue change requests after handling them. After a successful job action AgeUI queries the job again with a two-second timeout. Its state may still be unchanged. `absent` means the job was missing from the response. AgeUI does not attribute external changes to a user. A write failure logs `audit_write_failed` and cannot undo a completed command.

### Administrative checks

Set `AGEUI_ADMIN_ACTIONS=true` or pass `--admin-actions` on the backend and restart all API instances with the same setting. The flag overrides the environment. The default is off. Invalid boolean values prevent startup. On its own this enables a read-only check. It leaves personal job controls unchanged and does not enable cluster changes or management of other users’ jobs.

Run the backend as a dedicated unprivileged OS account, for example `ageui`. For this check it needs execution access to the configured Grid Engine clients and permission to read `qconf -sm`, `qconf -so` and `qhost -xml -q -F`. Keep the client binaries and installation directories outside its write access. Do not grant root, sudo or Grid Engine management privileges for this check. Commands run under the backend account. The caller's session login determines authorization.

In **Profile → Administration**, select a node and preview its queue instances. You need `admin.open`, `nodes.read`, `queues.read` and explicit Grid Engine manager or operator membership. AgeUI checks both role lists and the current permissions again before accepting confirmation. Missing lists or incomplete queue data stop the check. The preview expires after 60 seconds. Any change in the target list, state or slot counts requires a new preview.

In HA, startup adds `ageui_admin_confirmation` in PostgreSQL for one-time confirmations across replicas. The table stores digests and expiry times per cluster. Outside HA, restarting the backend invalidates pending previews.

### Grid Engine managers and operators

Enable `--admin-actions --admin-grid-role-actions` on all API instances using PostgreSQL, restart them and deploy the rebuilt frontend. The environment equivalents are `AGEUI_ADMIN_ACTIONS=true` and `AGEUI_ADMIN_GRID_ROLE_ACTIONS=true`. Explicit flags take precedence. An invalid boolean or a missing prerequisite prevents startup. Keep the option off unless the backend account is authorized to manage these lists through `qconf` on the administration host. The option itself grants no Grid Engine privileges.

In **Administration → Users**, a configured AgeUI administrator who is also an explicit Grid Engine manager can select a login and add or remove a manager or operator. For a login missing from the directory, clear the status and role filters, search for the full login and expand the exact-login entry. Check the spelling and both lists in the preview. This changes actual Grid Engine privileges. AgeUI assignments remain separate. You cannot change your own membership or that of `root`.

Both requests read `qconf -so` and `qconf -sm`. Confirmation executes one of `-ao`, `-do`, `-am`, `-dm` for exactly one login under the administrative lock. The API reads both lists again and updates the local snapshot. Other instances refresh on their next poll. The audit log records previews and confirmations separately. If verification fails, inspect both lists before retrying. AgeUI never retries the change automatically.

### Queue management on a node

Also set `--admin-queue-actions` or `AGEUI_ADMIN_QUEUE_ACTIONS=true` to allow changes. The default is off. Upgrade the frontend and all APIs and restart them with matching backend settings. The flag takes precedence. Invalid booleans or enabling changes without administrative checks prevent startup. Verify that the dedicated backend account can run `qmod` next to `qstat` with the necessary Grid Engine privileges. Do not run the API as root.

Drain also requires SQLite or PostgreSQL. Upgrade every API before use. In Administration select a node, enter the reason and confirm the preview. Running jobs continue. While a drain exists, AgeUI blocks manual queue changes on that node. The leader checks `qhost -xml -q -j` every 15 seconds and sends one inbox notice to the initiator when all queues are disabled and no jobs or occupied slots remain. No automatic reactivation occurs. Cancellation enables only still-disabled instances selected at the start. Check external changes before confirming. After an interrupted operation inspect the node and repeat cancellation if necessary.

On the **Maintenance calendar** tab in **Administration**, a Grid Engine manager or operator with Drain and announcement permissions can schedule up to 64 nodes together. Upgrade all API instances and restart the rebuilt frontend before scheduling groups. Existing single-node schedules remain valid without a database migration. Avoid mixed API versions while group windows exist. Click a node name in an active window to open it on the **Nodes** tab. Cancelling Drain requires separate confirmation.

Select the queues on each node. A full-node selection requires the queue list to remain unchanged. A subset affects only the selected instances. Each node can have multiple windows. From Drain to the expected end, one window per node is allowed, even across different queues. A new window may start exactly at the previous end. The form uses the profile time zone. One UTC announcement is shown to everyone from the warning time to the expected end or earlier closure.

Calendar symbols and colors identify scheduled, active, overdue, failed, completed and cancelled windows. A day can show several symbols. Select a date to see its hourly timeline, or select it again to return to the month. Times follow the profile time zone.

The calendar loads up to 200 windows for the cluster. Planned, active and failed windows take priority over completed and cancelled ones. Within each group, later Drain times appear first in the API response. Filters and pagination apply only to the loaded windows.

**Maintenance windows by node** shows the planned and active windows in the displayed period. Each row lists the affected queues. The bar runs from Drain to the expected end, and a vertical line marks the current time. Overdue windows extend to the current time until restoration is confirmed. Restored nodes drop out of the timeline. Use the node, queue and status filters to narrow the view. Select a row to jump to the full group card. The chart represents maintenance schedules and does not measure CPU or slot utilization.

**Reminders before Drain** lets you show the banner again 24 hours or one hour before Drain, or at both times. Set the first publication earlier than each selected reminder. Times are shown in the profile time zone. Existing and new windows default to no reminders. Each reminder marks the same announcement unread for all recipients, including those who already read it. No email is sent. Editing or ending the announcement separately stops its scheduled reminders.

After downtime, only the latest missed reminder is shown before Drain. Once Drain is due, missed reminders are skipped. Cancelling or replacing a window removes its pending reminders. The API creates the reminder table automatically on SQLite and PostgreSQL. Upgrade all API instances and restart the rebuilt frontend before enabling reminders.

Every 15 seconds the worker checks one due entry, revalidates the owner's permissions and all targets, and reserves the entire group before sending one Grid Engine command. If any node still has an active Drain, the next group fails without issuing that command. Edit or cancel failed entries. A command may partially succeed. Check the queues before recovery as uncertain commands are never replayed automatically.

In HA, only the leader runs the scheduler. After an election, the new leader checks for due windows in PostgreSQL. If the previous leader reserved a group but could not confirm the command result, the window stays active. Check the queues before confirming a retry.

Use **Start Drain now** before the planned Drain time to stop new jobs early. Check the listed queues and confirm. AgeUI checks permissions, the current queue list and overlapping windows, then cancels pending reminders and republishes the announcement. Running jobs continue.

Use **Extend maintenance** on an active window, including one past its expected end. Choose a future end later than the previous one in the profile time zone. AgeUI rejects conflicts and republishes the new end for everyone without running Drain again. The same confirmation for restoring queues is still required.

Use **Retry Drain** before the end of the window after correcting a failed start. If a command may have run partially, inspect queue states before confirming. AgeUI retries only still-enabled instances from the original recovery list. Restored nodes are skipped. A pending cancellation blocks the retry. If necessary, extend the active window first. Refresh after an interrupted request and check the current status before taking further action.

The owner receives a notification for each node when its selected queues are free. Jobs that cannot be attributed to a queue conservatively delay readiness. After work, confirm **Cancel drain** separately for each node. Only queues that were enabled at the start are restored. The group closes after the last confirmation.

With both administrative flags enabled, click the **Administration** shield at the top of a queue card. The **Queues** tab opens with that queue selected. You can switch queues using the dropdown. Expand **Manage queue state**. Choose the entire queue or one exact instance, select an action and review the preview. Grid Engine operators and managers receive `queues.manage` and must pass the same administrative read checks. Upgrade and restart the frontend and all APIs before use. The server discovers the current instances with `qhost`, skips nodes under Drain and instances in incompatible states, then rechecks the plan at confirmation. One `qmod` command targets only the approved names. A failed command may still affect some instances. Check the refreshed snapshot before retrying. Persistent audit requires SQLite or PostgreSQL.

Open **Manage queues** in node details or use **Profile → Administration**. In addition to the check permissions, node-based changes require `nodes.manage` as a Grid Engine operator or manager. AgeUI administrator membership alone does not grant this permission. Choose an action and queues on one host. Review full names and slots and confirm within one minute. AgeUI rechecks the selection and state with `qhost` before execution.

Disabling (`qmod -d`) stops new dispatches to selected instances. Running jobs continue. Enabling (`qmod -e`) clears the manual disable flag `d`. Other restrictions may still apply. Verify results after the next snapshot. Failures can leave partial changes. AgeUI never retries automatically. Use SQLite or PostgreSQL for persistent audit records.

The same flags also allow suspending selected queue instances (`qmod -sq`) and resuming them (`qmod -usq`). Review the affected jobs in Administration. Suspension can pause running jobs while they retain resources. Resume clears manual suspension (`s`) and preserves manual disablement (`d`). Other restrictions may still prevent execution. AgeUI blocks both actions during Drain and for states containing `S`, `C` or `A`. It rechecks the selected instances and their jobs with `qhost` and `qstat` before execution. Scheduling can still change after the check.

To clear queue errors, first fix the underlying problem. In Administration select instances marked `E`, review the preview and confirm. AgeUI runs `qmod -cq` on those instances only. It leaves job errors, manual disablement and suspension unchanged. New jobs may start immediately if no other restriction remains. Verify the next snapshot.

With both flags enabled, Grid Engine managers with queue change permissions can change the slot limit of one queue on one node. The backend account needs permission to run `qconf -mattr queue slots "[n1.example.org=8]" batch.q`. This creates or updates a persistent host override, so future changes to the queue default will no longer apply to that instance. Check used and reserved slots before confirming and verify the next snapshot.

With `--admin-actions` enabled, operators and managers with administrative read access can open **Full queue configuration** under **Administration → Queues**. The backend account needs permission to run `qconf -sq compute.q`. Queue changes may remain disabled. Opening the section or selecting Refresh fetches the definition, including access lists and command attributes. Search by parameter, value, full hostname or group. Filter for overrides to compare defaults with explicit settings. Reads are limited to 1 MiB and 1024 attributes. The ordinary queue summary still uses the local snapshot.

With both administrative flags enabled, Grid Engine managers with `queues.configure` can open **Full queue configuration → Edit queue configuration**. Upgrade all API instances and the frontend and restart them. The backend account must be able to run `qconf -sq` and `qconf -mattr queue seq_no 12 compute.q`. Choose one default per change, either the sequence number (`seq_no`), slots per instance (`slots`, 1–65535) or process priority (`priority`, −20 to 20). For slots, AgeUI checks `qhost` twice, at preview and confirmation. Active Drain blocks the change. The limit must cover used and reserved slots on each instance with the current default limit, including overrides equal to that default. Compare the highlighted values and unchanged host and group overrides before confirming. AgeUI rechecks the full definition and permissions, then verifies the updated setting by reading it back. The cluster action lock covers AgeUI confirmations. External administrators can still edit the queue concurrently. If verification fails, refresh and check the queue before requesting a new preview.

In **Administration → Queues**, select `load_thresholds` and a resource. Enter a nonnegative integer for INT, a decimal such as `1.5` for DOUBLE, a size such as `4G` for MEMORY or seconds or `1:30:00` for TIME. Select **Remove threshold** to delete one default. Removing the last default sets it to `NONE`. Review the entire list before applying. The backend needs `qconf -sc` for the resource catalog and `qconf -rattr queue load_thresholds` to replace the list including unchanged overrides. If the catalog is unavailable or the list cannot be parsed, threshold editing is hidden.

In **Administration → Queues**, choose `user_lists` to allow members of selected lists or `xuser_lists` to deny access. Exclusions take precedence. Choose **Add list** or **Remove list**, select one existing list and review the full change. Removing the last allowed list sets `user_lists` to `NONE`, lifting this restriction for everyone except excluded users. Removing the last exclusion clears this queue-level deny list. Host and group overrides remain in place. The backend reads names with `qconf -sul` and applies the attribute with `qconf -rattr queue`. Membership is neither read nor changed. If the catalog is empty or unavailable, the ACL controls are hidden.

In **Administration → Queues**, select `hostlist`, then add or remove one execution host or group. Review the affected instances. A host covered by another entry keeps its instance. Removing the last entry sets `NONE` and leaves the queue without hosts. Preview and confirmation use `qconf -sel`, `-shgrpl`, `-shgrp_resolved` and, for affected hosts, `qhost -xml -q -j`. An active Drain blocks changes on affected hosts. Removal requires an idle instance with zero used and reserved slots and no reported jobs. Missing data or unresolved groups block the operation. The backend needs permission to run `qconf -aattr queue hostlist` and `qconf -dattr queue hostlist`. AgeUI reads back the host list after the command. These checks cannot prevent simultaneous scheduler or external changes.

Bulk actions require both flags and SQLite or PostgreSQL. Upgrade and restart all APIs and the frontend. Startup adds the `ageui_batch` table automatically. Reports follow `AGEUI_AUDIT_DAYS`. On Nodes select individual nodes, all matches or groups. Only selections matching the active filters enter a new batch. Check the exact names and skipped nodes. A warning appears at 25% of configured queue slots. Queues may share hardware, so this is not physical capacity.

The accepting API processes nodes sequentially under the cluster action lock for up to five minutes. It rechecks each node, session and permissions before execution. Closing the dialog does not stop work. A restart can interrupt it. Pending results become uncertain after the deadline and commands are never replayed automatically. Review actual queue states before previewing failed nodes again. With `admin.audit.read`, open your reports under **Administration → Audit log → Batch history → Nodes**. Drain completion is tracked separately for each node.


### AgeUI role assignments in PostgreSQL

With `AGEUI_DB_DRIVER=postgres`, the backend creates the `ageui_roles` catalog and `ageui_user_roles` assignment table on the primary at startup. Initialization preserves existing grants. SQLite and deployments without a database use only the configured administrator list.

With PostgreSQL, **Administration → Users** is available only to administrators listed in `--admin-users` or `AGEUI_ADMIN_USERS`. Keep that configuration consistent across API instances. Search by login across recorded sign-ins, blocked accounts, active sessions, users with inbox preferences (created on profile load), cluster assignments, configured administrators and Grid Engine managers and operators.

Filter by sign-in block status and Grid Engine role. The API applies filters before returning the first 100 matches. Users in both the manager and operator lists match either filter. Select a row to open the user card over the list. Scroll through the sections in the dialog. Select **Close**, press Esc or click the dimmed backdrop to return to the filtered list. On phones the card fills the screen.

In **Overview**, review sign-ins and manage account blocks. In the card’s **Roles and permissions** section, choose an AgeUI administrator grant duration. Grants require a registered profile. Configured AgeUI grants are read-only. Grid Engine changes require separate activation. Database-only administrators cannot delegate access. Changes appear in the audit log when auditing is enabled.

**Last sign-in** shows the time in your profile time zone and the sign-in method. Expand **Previous sign-ins** for up to nine earlier entries. PostgreSQL keeps the ten most recent successful LDAP or OIDC sign-ins per cluster and login, even after logout or session expiry. Failed attempts, token renewals, IP addresses and devices are excluded from this history.

The API creates `ageui_login_history` automatically on startup. Upgrade all API instances and restart the rebuilt frontend. Only updated instances record new sign-ins. Earlier sessions are not backfilled.

**Current activity** shows the user's job counts by status. A grouped array range counts as one row, just as in **Jobs**. Used slots, queues and full node names come from running and suspended jobs. The section requires `jobs.read.own` for your own activity and `jobs.read.all` for another user. Enable cluster job lists to grant the latter permission.

The section refreshes with the jobs view. The refresh icon reads the latest server snapshot without starting a Grid Engine query. The timestamp uses your profile time zone. A warning marks stale data. **Open jobs** clears the current job filters and opens **My jobs** for your login or **All jobs** filtered to the selected owner. Upgrade the API instances before enabling the rebuilt frontend.

Scroll to **Active sessions** in a user card to see the sign-in method, IP at sign-in, approximate browser and OS, sign-in time, last request and expiry. Automatic refresh counts as a request. HA shares sessions across API instances in the cluster and updates last activity at most once per minute. Without HA only local sessions are visible. Confirm ending one session or all sessions for that login. Your current session is protected. When enabled, audit records the actor, target login and number of sessions ended. Users can sign in again. The provider session and running Grid Engine jobs are unaffected.

Expand **Permissions** under **Roles and permissions** in the user card to see effective permissions and the reason for each decision. Review both gains and losses before confirming a grant or revocation. A matrix denial for administrators can remove permissions when granting the role. Extensions only change the expiry. The preview reflects the time of the request. Individual operations still check object access, Grid Engine roles and server settings.

The UI defaults to one hour. Select 1, 7 or 30 days (24 hours each), a date and time in the profile time zone, or permanent access. Confirm the grant. Extensions add time to the current expiry or set a later end date. You can revoke access early. The server ignores expired roles during authorization. Expired roles can be granted again. Update all API instances before the frontend.

The built-in table `ageui_user_roles` supports only `user` and `administrator`. Signed-in users have basic access without an explicit `user` row. The `administrator` role adds a profile badge and access to the Administration section. Grid Engine alone determines `manager` and `operator` membership. Neither grants the AgeUI administrator role.

The table lists current features. The `administrator` column assumes a regular Grid Engine account. Users who hold both roles retain the capabilities of each.

| Capability | user | operator | manager | administrator |
| --- | --- | --- | --- | --- |
| Overview, nodes, queues and events | Yes | Yes | Yes | Yes |
| Own jobs, history, reports and job actions | Yes | Yes | Yes | Yes |
| List other users’ active and completed jobs | If `jobs-visibility=all` | If `jobs-visibility=all` | If `jobs-visibility=all` | If `jobs-visibility=all` |
| Administration section | No | Yes | Yes | Yes |
| Cluster data and infrastructure notifications | No | Yes | Yes | No |
| Certificate notifications | No | No | Yes | No |
| Operator holds, suspension, resumption, rescheduling, cancellation and priority changes for other users’ jobs | No | Opt-in | Opt-in | No |

To grant access for seven days, substitute your `AGEUI_METRICS_CLUSTER_ID` and exact session login below. Replace the expiry expression with `NULL` for a permanent grant. Running the statement again updates the expiry.

```sql
INSERT INTO ageui_user_roles (cluster_id, username, role, granted_by, expires_at)
VALUES ('production-ge', 'ivanov', 'administrator', current_user, now() + interval '7 days')
ON CONFLICT (cluster_id, username, role) DO UPDATE
SET granted_by = excluded.granted_by, granted_at = now(), expires_at = excluded.expires_at;
```

To revoke the database grant for the same cluster and login, run the following statement.

```sql
DELETE FROM ageui_user_roles
WHERE cluster_id = 'production-ge' AND username = 'ivanov' AND role = 'administrator';
```

Reload the page to verify the change. The backend reads assignments from the primary on each profile request without a restart. Expired rows remain stored and are ignored. AgeUI does not copy `AGEUI_ADMIN_USERS` into the database. If both sources grant access, also remove the login from every backend configuration and restart those instances for a full revocation.

### PostgreSQL permission overrides

The built-in matrix above applies by default. On startup the backend creates `ageui_role_permissions` to store overrides per `AGEUI_METRICS_CLUSTER_ID`. SQLite and deployments without a database keep the built-in policy. Upgrade every API instance before changing the policy. Older versions ignore these restrictions.

Configured administrators can open **Administration → Roles and permissions**. Select a role, change one override and confirm the old and new values. **Default** removes the override. Changes affect all members of that role in the current cluster. If someone changed the rule first, review the reloaded value before saving again. When audit is enabled it records the role, permission and both values.

**Custom roles.** Create a role such as `reviewer` in the matrix. Use 1–48 lowercase ASCII letters, digits, hyphens or underscores, starting with a letter. Built-in role names and `unknown` are reserved. A new role starts with no overrides. Select it to change rules. The preview counts affected members and shows gains and losses, including dependent permissions. Counts reflect the preview time. Saving checks the previous cell value.

In a registered user’s card select the role and review changes before assigning or removing it. Membership lasts until removed. Several roles can coexist. An explicit denial on any custom role takes precedence over grants. An explicit grant can restore access removed from the user baseline. Server prerequisites, Grid Engine membership and administrative privileges remain separate. The profile includes custom names in `ageuiRoles`. When audit is enabled it records creation, rule changes and assignments.

**Blocking sign-in to AgeUI.** An administrator listed in `AGEUI_ADMIN_USERS` opens Administration → Users, selects a user and chooses Block sign-in. Enter a reason and a deadline in the profile time zone or choose Until manually unblocked. Select Unblock sign-in and enter a reason to release the account early. The caller and configured administrators are protected. When auditing is enabled, `users.block` and `users.unblock` record the actor, target, reason and term. Keep secrets out of the reason.

The block covers the exact case-sensitive login in the current cluster across LDAP and OIDC. Block aliases separately. Revoked sessions remain invalid after release or expiry. Provider accounts, role grants and Grid Engine jobs are unchanged.

Upgrade and restart all API instances and the rebuilt frontend first. The API creates `ageui_account_blocks` in PostgreSQL. HA deletes shared sessions in the same transaction as the block. For local sessions, each authenticated request checks the account generation on the primary. A failed check denies access with 503. Blocking is unavailable with SQLite or without a database.

**LDAP/OIDC role mappings.** Upgrade and restart every API instance and the rebuilt frontend. Open Administration → Roles and permissions → Role mappings. The API creates PostgreSQL table `ageui_role_mappings` and adds `mapping_ids` to HA sessions. Rules start empty. Administrators in `AGEUI_ADMIN_USERS` manage them. Changes are audited when auditing is enabled.

Enter the bound LDAP entry's full `memberOf` value (source `ldap.memberOf`, e.g. `cn=ops,ou=groups,dc=example,dc=org`) or a string from a verified ID token array. Sources `oidc.groups`, `oidc.roles`, `oidc.realm`, `oidc.client` read `groups`, `roles`, `realm_access.roles`, `resource_access.<client_id>.roles` for this client respectively. Matching is exact and case-sensitive. Missing or malformed values grant nothing. Only use trusted attributes users cannot edit.

Each source and name (up to 512 bytes) maps to 1–64 roles including `user`, `administrator` and custom roles. They combine with direct assignments under the existing matrix. Grid Engine membership remains separate and unchanged. Background processes without a session do not inherit mappings. Deletion, disabling or replacement invalidates the old rule at the next check. When OIDC refresh returns a verified ID token, AgeUI recomputes matches from its claims and current rules for the triggering request and subsequent requests on all HA instances. Missing or malformed claims remove matches for that source. Without a new ID token, existing matches remain until a new ID token or sign-in. LDAP membership changes require signing in again. Revoke active sessions for urgent removal.

On startup the API adds `ageui_custom_roles`, `ageui_custom_permissions` and `ageui_custom_members` on the PostgreSQL primary, preserving existing data. Upgrade and restart all API instances before enabling custom rules, then deploy the rebuilt frontend. Older instances ignore these rules, including denials.

- `user` sets the baseline for all signed-in users, including administrators. Set it to `false` to remove the baseline grant.
- For `operator`, `manager` and `administrator`, `true` grants an exception and `false` overrides any other applicable grant. Grid Engine supplies one role, with manager taking precedence. If the Grid Engine role is unknown, an explicit operator or manager denial blocks the operation until membership is known.
- Deleting a row removes its override. Role assignments remain independent of permission changes. The matrix cannot change job ownership or Grid Engine privileges.

| API operations | Configurable permissions |
| --- | --- |
| Active jobs and actions on own jobs | `jobs.read.own`, `jobs.read.all`, `jobs.manage.own`, `jobs.watch.own` |
| Manage own links and resolve a shared token | `jobs.share.own`, `jobs.share.resolve` |
| History, reports and server-side search | `history.read.own`, `history.read.all`, `reports.read.own`, `search.read` |
| Resources, events, metrics and notification center | `nodes.read`, `queues.read`, `events.read`, `metrics.read`, `notifications.own` |
| Service notifications | `notifications.data`, `notifications.infrastructure`, `notifications.certificates` |

Permissions apply to the corresponding API operations. Built-in rules control profile access, personal sessions and the administration section. The table cannot enable reserved actions. Cluster lists require `AGEUI_JOBS_VISIBILITY=all` and both read permissions for that list. Server-side search also requires `history.read.own`.

The UI filters navigation, startup choices, overview blocks, search results and job actions using the effective permissions. Active jobs and history have separate scopes. Listing another user's jobs does not grant access to their details or actions. If the saved page is unavailable, AgeUI opens the first available view. When the application detects changes to data access or actions, it reloads the page in the same session to clear cached data. Unsaved edits can be lost. Without active job access, the visible page checks the profile every minute. Restricting one route does not redact fields returned by other permitted routes.

For example, to allow only managers and AgeUI administrators to request personal reports in cluster `production-ge`, run the following statement.

```sql
INSERT INTO ageui_role_permissions (cluster_id, role, permission, allowed)
VALUES ('production-ge', 'user', 'reports.read.own', false),
       ('production-ge', 'manager', 'reports.read.own', true),
       ('production-ge', 'administrator', 'reports.read.own', true)
ON CONFLICT (cluster_id, role, permission)
DO UPDATE SET allowed = excluded.allowed;
```

Delete these overrides to restore the defaults for the three roles.

```sql
DELETE FROM ageui_role_permissions
WHERE cluster_id = 'production-ge' AND permission = 'reports.read.own'
  AND role IN ('user', 'manager', 'administrator');
```

Each API process reads the cluster’s built-in and custom overrides from the primary in one query every 2 seconds and atomically replaces its in-memory snapshot. This requires no extra persistent connection. Changes apply after the next synchronization, including in existing sessions. Reload the page to update list selectors. The backend queries individual administrator and custom role assignments on the primary when they affect a decision. It rechecks rules on the primary immediately before a job command or share creation.

If a refresh fails or the snapshot is over 6 seconds old, affected requests return `503 permissions_unavailable` until a successful refresh. Denied requests return `403 forbidden`. Look for `permissions_refresh_failed` and `permissions_refresh_restored` in the logs.

The [Agents tab](agent.md#agents-in-administration) uses `admin.system.read` and needs no additional settings.

## System status

Open **Profile → Administration → System status** with `admin.system.read` (AgeUI administrators). The page reads the latest sample every 15 seconds. Manual refresh reads the snapshot without launching commands. Collection runs even when Prometheus export is disabled. Rebuild and restart both services to upgrade. No new settings are required.

The page identifies the API serving the request. Pools, cache, running workers and counters describe that process. The HA leader runs background tasks and samples the mail queue. PostgreSQL table and index sizes include all clusters sharing the schema. WAL Δ measures received bytes awaiting replay. Grid Engine status reflects snapshot freshness. Ø indicates the mean since startup. HTTP p95 and p99 are upper histogram bucket bounds since startup. TLS warnings begin 30 days before expiry.

HA startup automatically creates `ageui_ha_instance`. Each upgraded API reports every five seconds. Entries become stale after 15 seconds and expire after one day. Leadership is checked against the current election term. Older APIs are absent during a rolling upgrade.

## Prometheus

[Grafana dashboard and alerts](monitoring.md)

Export is disabled by default. Add `--prometheus-enable` to each service command or set `AGEUI_PROMETHEUS_ENABLE=true`. Override the address with `--prometheus-listen` or `AGEUI_PROMETHEUS_LISTEN`. The dedicated HTTP listener exposes `GET /metrics` without authentication or TLS. Restrict access to the monitoring network. A local Prometheus configuration follows.

The optional [agent exporter](monitoring.md#grid-engine-agents) uses the same flags and defaults to `127.0.0.1:9093`.

```yaml
scrape_configs:
  - job_name: ageui-backend
    static_configs:
      - targets: ["127.0.0.1:9091"]
  - job_name: ageui-frontend
    static_configs:
      - targets: ["127.0.0.1:9092"]
```

Scrape each replica directly. Both components expose Go and process metrics, build information, readiness and HTTP statistics by route template. The frontend tracks proxy errors. Backend HA, database and authentication metrics include a `cluster` label. In HA use `max by (cluster) (ageui_auth_sessions_active)` because replicas share sessions.

The backend checks database pools, SQLite and WAL sizes and session counts every 15 seconds. Scrapes run no SQL or Grid Engine commands. Storage operation durations include connection waits and data processing. In healthy HA deployments the sum of `ageui_ha_leader` per cluster is 1.

| Group | Metrics prefixed with `ageui_` |
| --- | --- |
| AgeUI | `build_info`, `start_time_seconds`, `ready` |
| HTTP | `http_requests_total`, `http_request_duration_seconds`, `http_requests_in_flight`, `http_response_bytes_total`, `http_rate_limited_total`, `proxy_errors_total` |
| HA | `ha_enabled`, `ha_leader`, `ha_epoch`, `ha_leader_changes_total`, `ha_election_errors_total`, `ha_fenced_writes_total` |
| HA snapshots | `ha_last_sync_timestamp_seconds`, `ha_snapshot_bytes`, `ha_snapshot_revision`, `ha_sync_duration_seconds`, `ha_sync_errors_total` |
| DB | `db_up`, `db_connections_open`, `db_connections_in_use`, `db_connections_idle`, `db_connection_wait_seconds_total`, `db_query_duration_seconds`, `db_errors_total`, `db_timeouts_total` |
| SQLite | `db_sqlite_size_bytes`, `db_sqlite_wal_bytes` |
| Auth | `auth_attempts_total`, `auth_sessions_active`, `auth_logout_total` |
| LDAP | `ldap_request_duration_seconds`, `ldap_requests_in_flight`, `ldap_errors_total` |
| Grid Engine | `grid_engine_commands_total`, `grid_engine_command_errors_total`, `grid_engine_command_timeouts_total`, `grid_engine_command_duration_seconds`, `grid_engine_commands_in_flight`, `grid_engine_commands_waiting` |
| Grid Engine snapshots | `grid_engine_snapshot_timestamp_seconds`, `grid_engine_snapshot_stale`, `grid_engine_jobs`, `grid_engine_nodes`, `grid_engine_queues`, `grid_engine_slots`, `grid_engine_slots_used` |
| Accounting | `accounting_size_bytes`, `accounting_committed_bytes`, `accounting_lag_bytes` |
| History | `history_import_progress_percent`, `history_import_ready`, `history_import_last_update_timestamp_seconds`, `history_import_records_total`, `history_import_skipped_total`, `history_import_errors_total`, `history_import_duration_seconds` |
| Access | `csrf_rejected_total`, `access_denied_total`, `job_shares_total`, `job_shares_active` |
| TLS | `tls_enabled`, `tls_certificate_expiry_timestamp_seconds` |

Job, queue and node snapshots are sampled every 15 seconds. The `source` label is one of `jobs`, `queues` or `nodes`. A value of `snapshot_stale=1` means the snapshot is missing or marked stale. Slots are summed across queues, which can share hosts. Command durations include time waiting for execution capacity.

With archiving enabled, `ageui_accounting_lag_bytes` measures the gap between the last observed file size and the committed import offset, including any incomplete trailing line. Progress of 100% refers to the initial import. The `history_import_skipped_total` counter includes parser rejections on retries. In HA read file gauges from the current leader and avoid summing replica snapshots.

Access denials include missing sessions, invisible jobs and unavailable links. Origin rejections are counted separately. Labels omit users, host names, job IDs and tokens. Certificate expiry covers the HTTPS certificate loaded by the component at startup. To check remaining days use

```promql
(ageui_tls_certificate_expiry_timestamp_seconds - time()) / 86400
```

## Multiple replicas

By default each backend keeps sessions and counters in memory and polls the cluster independently. Use session affinity in this mode. Restarting a backend requires signing in again.

### Active-active API and active-standby background workers

Enable `--ha-enable` on every backend for the cluster. Add the same settings to each backend's LDAP and Grid Engine configuration.

```sh
export AGEUI_HA_ENABLE=true
export AGEUI_DB_DRIVER=postgres
export AGEUI_DB_POSTGRES_DSN_FILE=/run/secrets/ageui-postgres
export AGEUI_METRICS_CLUSTER_ID=production-ge
export AGEUI_METRICS_WRITE=true
export AGEUI_ACCESS_URL=https://ageui.example.org
```

1. Use one writable PostgreSQL 14+ primary with permission to create tables and indexes. Advisory locks require session affinity to PostgreSQL. Avoid transaction pooling. Set `connect_timeout` in the DSN. Use a unique cluster ID per cluster and authentication domain.
2. In remote mode use the same agent or ordered list on every replica. In local mode mount the same read-only `accounting` source at the same path on every replica. PostgreSQL stores the full history. Stop all older replicas before starting the new version.
3. Balance multiple frontend/backend pairs behind one public origin or point `AGEUI_BACKEND_URL` at an API load balancer. Route to both `200` responses from `GET /api/readyz` (`{"leader":true}` and `{"leader":false}`). Remove replicas returning `503`. Avoid automatic retries of mutations. Configure trusted proxies according to the source addresses visible to the frontend.
4. Match limits, session TTL, resource settings and metrics configuration on all replicas. API and login quotas are shared across replicas. Concurrency caps remain per process. PostgreSQL stores token digests, expiration times, usernames and snapshots. Sign in again when switching from standalone mode.

The leader polls Grid Engine, imports history, records metrics and events and runs cleanup. All replicas serve API requests including manual refresh and job actions. Election and snapshot synchronization run at two-second intervals, so data may differ briefly. PostgreSQL outages affect API availability. Failover time depends on connection loss detection and load balancer settings. Look for `ha_leader_acquired` and `ha_leader_released` in the logs. Provide redundancy for the load balancer, database and shared storage separately.

Set `AGEUI_TEST_HA_DSN` to a disposable database and run `go test -tags=integration ./tests -run TestPostgresHA -count=1 -v`. This creates a temporary schema, kills the test leader, interrupts the election connection and drops the schema.

## API limits and backend HTTPS

**With HA disabled.** Each backend process maintains independent one-minute counters. Logout remains available when throttled. Import status uses only the general limits. Use positive query timeouts and leave headroom below the 20-second HTTP write timeout.

For two hosts, add these variables to the existing settings and restart both services. Use the same public `AGEUI_ACCESS_URL` on both. Trust only the frontend source address for `X-Forwarded-For`. The backend hostname must match the certificate SAN. Omitting both certificate and key keeps HTTP enabled.

~~~sh
# Backend
export AGEUI_BACKEND_LISTEN=192.0.2.20:8001
export AGEUI_BACKEND_TLS_CERT_FILE=/etc/ageui/backend.crt
export AGEUI_BACKEND_TLS_KEY_FILE=/etc/ageui/backend.key
export AGEUI_LOGIN_TRUSTED_PROXIES=192.0.2.10

# Frontend
export AGEUI_BACKEND_URL=https://backend.example.org:8001
export AGEUI_BACKEND_CA_FILE=/etc/ageui/ca.pem
~~~

## SMTP and user email

Sending is disabled by default. This example uses a corporate SMTP server with STARTTLS and password authentication.

```sh
export AGEUI_SMTP_ENABLED=true
export AGEUI_SMTP_HOST=smtp.example.org
export AGEUI_SMTP_PORT=587
export AGEUI_SMTP_SECURITY=starttls
export AGEUI_SMTP_FROM=ageui@example.org
export AGEUI_SMTP_USERNAME=ageui
export AGEUI_SMTP_PASSWORD_FILE=/run/secrets/smtp-password
export AGEUI_EMAIL_SOURCE=auto
```

Each variable has a backend flag. Remove the `AGEUI_` prefix, lowercase the name and replace underscores with hyphens, e.g. `--smtp-password-file`.

- `AGEUI_SMTP_SECURITY` supports mandatory STARTTLS (`starttls`, default), implicit TLS (`tls`, usually with port 465) or `none` for a trusted relay without encryption or authentication. The default port is 587. Set `AGEUI_SMTP_CA_FILE` to an additional PEM CA bundle if needed.
- For AUTH PLAIN provide both the username and a single-line password file readable only by the backend account. Omit both for a relay without authentication. `AGEUI_SMTP_FROM_NAME` defaults to AgeUI. `AGEUI_SMTP_TIMEOUT` defaults to 15s and cannot exceed 15s.
- In `auto` mode LDAP reads the signed-in user's own `AGEUI_LDAP_EMAIL_ATTRIBUTE` (default `mail`) after bind. OIDC requests the `email` scope and reads `AGEUI_OIDC_EMAIL_CLAIM` (default `email`) from the ID token only when `email_verified=true`. Ensure verification applies to the selected claim.
- Optionally set `AGEUI_EMAIL_TEMPLATE='{username}@example.org'` for fallback only when usernames reliably map to mailboxes. Modes `ldap`, `oidc` and `template` restrict resolution to one source. Missing addresses do not block sign-in.
- Configure all HA replicas identically. Address and source are stored in the session, backed by PostgreSQL in HA. After changing settings, sign in again and open Settings → Email → Send test email. Success means acceptance by the SMTP server.
### Favorite nodes and queues

In Settings → Notifications, choose channels under Favorite nodes and Favorite queues. These options are off by default. Each setting applies to all starred objects of that type in the current cluster. Removing a star stops new notices for that object.

AgeUI compares successful qhost snapshots. Node events cover availability, configured slots and Grid Engine load alarms (`a`, `A`) including recovery. Queue events cover instance state, slots per host and membership changes. When the same load alarm matches both subscriptions, the node takes precedence. The first snapshot and past events do not trigger notices.

### My jobs

In Settings → Notifications, choose In app, Email, both or neither for each event. Waiting and running thresholds are independent for each channel. Changes save automatically. By default only failed completions are enabled in the app and email is opt-in. Existing subscriptions are preserved. Both channels require writable SQLite or PostgreSQL storage. Email also requires SMTP and a profile address.

- Job action results indicate whether Grid Engine acknowledged a hold, release or cancellation request from AgeUI. State transitions are tracked separately.
- Active job snapshots detect starts, holds, suspensions, resumptions, entry into the error state (Eqw), long waits and long runs. The first snapshot is a baseline. Short transitions between snapshots may be missed. Thresholds accept 1 to 525600 minutes.
- New accounting lines determine completion. A nonzero failed or exit_status indicates failure. Historical imports do not trigger messages.
- The backend checks job data every 5 seconds. Active snapshots normally update every 30 seconds. Each email contains up to 50 entries and a count of the remainder.
- The profile database stores the subscription and address. Delivery continues after logout. Signing in with a different or unavailable address removes the previous subscription. In HA only the leader sends messages. Profile test emails are sent separately without retries.

### Email contents

Test emails and notifications include both HTML and plain text in a single `multipart/alternative` message. The email client chooses the format. No external images or fonts are needed. Use **Send test email** in your profile to check the layout in your interface language. Messages queued before the upgrade retain their plain text format.

The array progress bar shows successful tasks in green, failures in red and tasks without results in gray. See the [desktop](../screenshots/notification-array.png) and [mobile](../screenshots/notification-array-mobile.png) examples in Russian.

The interface language is saved when subscriptions change. Existing subscriptions use English until edited. Timestamps use the profile time zone or UTC when unset. Set `AGEUI_ACCESS_URL` to the public AgeUI origin. Links open a job after sign-in and match both job ID and submission time. Completed job cards offer report generation.

Messages include available job, queue, node and slot details. Completed jobs include runtime, CPU time, exit codes and peak virtual memory (`maxvmem`, distinct from RSS). Suggested causes for codes 137 and 139 require confirmation. Submission commands and environment variables are excluded.

- With a recognized explicit numeric `qsub -t` range (e.g. `1-99:2`, up to one million tasks), AgeUI aggregates one result per task number from subscription onward and compares the count with the expected range. Progress is stored by cluster, owner, job ID and submission time. It expires after 90 days of inactivity. Changing the subscription resets aggregation.
- Without a recognized range, the summary covers only the current accounting read. Disappearance from the active snapshot does not confirm array completion.
- Summaries include success and failure counts, up to 30 failed task IDs, the span from earliest start to latest end, summed CPU when every task has a value and maximum `maxvmem`. Either completion subscription enables both counters. Only matching events trigger delivery.

### One-time job completion subscriptions

The **Actions** column shows a single available command directly or a **⋮** menu for multiple commands. With persistent storage and the corresponding permissions, use the bell to manage a subscription or the share icon to open the sharing dialog for your own jobs. Both dialogs open over the table without opening the job card. A link is created only after confirmation in the dialog.

Open one of your active jobs and select the bell next to the sharing button. Select In app, Email or both and choose Save. A filled bell indicates an active subscription. Select it again to edit the channels or unsubscribe.

A subscription requires a non-array job with a known submission time, SQLite or PostgreSQL, and a readable `accounting` file. Email also requires SMTP and a valid session address. Subscriptions survive logout and backend restarts.

AgeUI matches the cluster, owner, job ID and submission time. Each selected channel fires once on completion, including failure. The inbox channel closes when the entry is saved and the email channel closes when mail is queued. Normal SMTP retry rules apply. Matching profile preferences do not generate duplicates. Cancelling a one-time subscription leaves profile preferences unchanged. No alert is generated without a completion record in `accounting`.

### System notifications

The inbox requires SQLite or PostgreSQL. Loading the profile registers a recipient. The table shows default grants. Eligible users receive notices in the inbox by default, including while offline. In profile settings they can disable individual categories or opt into email separately when SMTP and a verified address are available. Disabling a channel affects future deliveries. Revoking a grant also hides existing items and excludes them from counts and read receipts.

| Filter | Recipients | Events |
|---|---|---|
| Cluster data | Operators and managers | Initial history archive import completed, stale and restored job, queue and node snapshots |
| Infrastructure | Operators and managers | Failures and recoveries of qstat, qstat -g c, qhost, accounting import, database connections, SMTP, LDAP and OIDC. HA leader changes |
| Certificates | Managers | Backend HTTPS or SMTP certificate expires within 14 days, expires or is renewed |

The backend checks every 15 seconds. A failed poll or two missed refresh intervals (60 seconds for jobs, 120 for nodes and queues) mark a snapshot stale. Repeated checks of the same failure generate no duplicates. Recovery appears separately with the outage interval. Routine archive updates do not trigger import completion notices.

In HA the leader queues deliveries. The backend checks the category and `notifications.own` for each recipient and checks again before SMTP delivery. When Grid Engine lists are unavailable, the latest transition for each source remains pending. Startup upgrades the PostgreSQL permission constraint in place. Upgrade all API instances before inserting new keys. Remove these keys before rolling back to an older version. To grant all three categories to AgeUI administrators and restrict operators to cluster data, replace the example cluster ID and run the following SQL.

```sql
INSERT INTO ageui_role_permissions (cluster_id, role, permission, allowed) VALUES
  ('production-ge', 'administrator', 'notifications.data', true),
  ('production-ge', 'administrator', 'notifications.infrastructure', true),
  ('production-ge', 'administrator', 'notifications.certificates', true),
  ('production-ge', 'operator', 'notifications.infrastructure', false)
ON CONFLICT (cluster_id, role, permission) DO UPDATE SET allowed = excluded.allowed;
```

During an inbox database outage the process remembers the start time in memory. The notice appears when connectivity returns if that state survives. Use Prometheus for independent monitoring. SMTP certificate expiry requires a successful TLS connection. Monitor frontend and external proxy certificates separately.

### Inbox retention

| Backend flag | Environment variable | Default |
|---|---|---|
| `-notifications-read-days` | `AGEUI_NOTIFICATIONS_READ_DAYS` | `30` |
| `-notifications-unread-days` | `AGEUI_NOTIFICATIONS_UNREAD_DAYS` | `90` |
| `-notifications-max-per-user` | `AGEUI_NOTIFICATIONS_MAX_PER_USER` | `1000` |
| `-notifications-cleanup-interval` | `AGEUI_NOTIFICATIONS_CLEANUP_INTERVAL` | `1h` |

The backend cleans the inbox when workers start and then at the configured interval. In HA only the leader runs cleanup. Read and unread lifetimes start at creation or the last group update, including recovery. Marking an entry read changes its lifetime without resetting its age.

After expiry, the per-user cap applies separately in each cluster. Cleanup removes the oldest read entries first, then the oldest unread entries. Open incidents count towards the cap and survive even above it. Set retention to 1–36500 days, a positive cap and an interval of at least one minute.

On first use of an existing SQLite inbox, the backend rebuilds the table in a transaction preserving IDs. Allow disk space for a temporary copy of the inbox table. Cleanup leaves the email queue and job history intact.

### Grouping and recovery

- The inbox shows the first event immediately and groups similar notices for 60 seconds. Array groups use job ID, submission time and outcome. Individual job failures remain separate. Summaries show a total and up to 50 examples. See job history and cluster events for details.
- The first successful snapshot establishes a baseline for favorite nodes and queue instances. Problems require two consecutive successful observations. Brief changes remain in the event feed. Capacity and queue membership changes require no confirmation.
- Intermediate states update the same record silently. AgeUI keeps the start time, transition count and up to 20 recent states. An ongoing problem triggers a reminder after 30 minutes. Recovery marks the entry unread again and shows its duration. Groups of up to 50 incidents show partial recovery.
- Email batches cover 60 seconds. Individual job failures and Eqw bypass this delay. Each recipient in a cluster has a rolling limit of 10 automatic SMTP attempts per five minutes including retries. Excess messages wait for capacity and compatible new deliveries are combined. Deferrals do not consume retry attempts. Test messages have a separate limit.
- Incident state and delivery limits persist in the database. Intervals are shared across users.

### Notification queue

AgeUI persists messages in SQLite or PostgreSQL. Eligible messages are sent at the next queue check (once per second when idle). Before each attempt AgeUI checks the address and preferences. Changing either cancels pending messages from the previous subscription.

- Transient SMTP or network errors trigger retries at intervals of 1, 5, 15, 60 and 240 minutes. Messages leave the queue after six attempts, an SMTP 5xx response or 24 hours. Look for `job_notification_retry` and `job_notification_failed` in the logs.
- AgeUI commits the accounting offset together with queued messages. After restart or failover it catches up on new completions from the past 24 hours. First startup or a path change starts reading at the end of the file. On truncation or a checkpoint mismatch, local reads resume at the end of the file and remote reads pause until a compatible source returns. The first active job snapshot after restart establishes a new baseline.
- HA requires shared PostgreSQL and a common accounting path. An interrupted attempt becomes eligible again one minute after it started. If SMTP accepted a message before a database write failed, a duplicate with the same `Message-ID` is possible.
