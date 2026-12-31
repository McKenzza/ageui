# AgeUI infrastructure for high workloads

[Documentation](README.md) · [На русском](../ru/infrastructure.md)

[Architecture](architecture.md#4-independent-scaling-and-high-availability) · [Configuration](configuration.md) · [Monitoring](monitoring.md)

The goal is to keep job browsing responsive while AgeUI imports accounting records, calculates statistics and generates annual reports. The initial test assumes one cluster, about 40 GB of raw accounting data, millions of job executions and up to 50 concurrent users. Before purchasing hardware, confirm peak concurrency, data growth and latency targets for your deployment.

To route history and report reads separately and resume standby reads automatically, use a build that includes the changes through commit `61b0e80`. These changes landed after the preparation of v1.14.0. Before deployment, check the backend binary's help output for `--history-read-mode` and `--history-replica-retry-interval`.

## Resource request

The proposed load test environment includes spare capacity. Performance on the target cluster has yet to be measured. Resource figures are per instance, except for the totals.

| Component | Instances | vCPUs | RAM, GiB | Disk, GiB | Purpose |
| --- | ---: | ---: | ---: | ---: | --- |
| Frontend | 2 | 2 | 4 | 20 | Serve static assets and proxy API requests |
| Backend | 3 | 8 | 16 | 40 | All three serve API requests. One leader polls the cluster and imports history |
| PostgreSQL primary | 1 | 16 | 64 | 500 | Writes, sessions, HA coordination, maintenance and fallback reads |
| PostgreSQL history standby | 1 | 16 | 64 | 500 | History pages, search, job details and statistics |
| PostgreSQL report standby | 1 | 16 | 64 | 500 | Isolate heavy reports from interactive reads |
| **Total** | **8** | **76** | **248** | **1660** | Excludes load balancers, backups and monitoring |

For each database server, the disk figure is usable capacity after storage redundancy for data, indexes, temporary files and WAL. Provision database OS disks separately. Use SSD or NVMe storage with guaranteed sustained write performance. Measure synchronous write latency under load and avoid CPU and disk contention with other VMs. Place instances of each tier on separate physical hosts. Start with 10 Gbit/s for database and storage traffic and a round-trip time (RTT) of 1 ms or less within the site. Measure RTT, throughput and disk latency while imports and replication run together.

If only two database servers are available, use one physical standby for both read workloads. Compare page latency during concurrent reports with the three-server configuration. A dedicated report standby is worth adding when measurements show CPU or disk contention. It will still leave history pages and statistics on the same history standby.

## Placement and networking

Use the [two-tier load balancing architecture](../architecture/04-scale.svg). Requests pass through the public endpoint, a frontend, the internal API load balancer and one ready backend. Both load balancers should tolerate the loss of one node. Send API traffic to all ready instances, including followers. Start with least-request balancing.

| Source | Destination | Access |
| --- | --- | --- |
| Users | Public AgeUI endpoint | HTTPS 443 |
| Ingress load balancer | Each frontend | Probe `GET /healthz` |
| Frontend | Internal API endpoint | `AGEUI_BACKEND_URL`, for example `https://api.ageui.example.org` |
| API load balancer | Each backend | Probe `GET /api/readyz`. Accept 200 for either value of `leader` and remove instances returning 503 |
| Backend | Three PostgreSQL endpoints | TCP 5432 by default, separate endpoints for writes, history and reports |
| Standby | Primary | PostgreSQL streaming replication |
| Backend | Grid Engine and file service | Configured qmaster port and access to shared files |
| Backend | LDAP, OIDC, SMTP | Endpoints of the enabled providers |
| Prometheus | Each backend, frontend and optional agent | HTTP `/metrics`, ports 9091, 9092 and 9093 respectively by default, monitoring network only |

Enable Prometheus metrics on both tiers. The listener binds to loopback by default. For remote scraping, set `AGEUI_PROMETHEUS_LISTEN` to the monitoring interface address and port, or use a local agent.

Agree on the protocol and port for each internal connection. The built-in HTTP servers listen on loopback ports 8000 and 8001 by default. For separate VMs, configure private listening addresses or local proxies. For built-in HTTPS, configure the TLS address and certificates as described in [Direct access by HTTPS](configuration.md#direct-access-by-https). Configure DNS and clock synchronization. Forward the original client address through trusted proxies. Disable automatic retries of requests that change state on both load balancers. Test the end-to-end path with `/api/healthz`.

## Grid Engine requirements

The following requirements describe `local` mode. With [remote access](../architecture/05-agent.svg), client installation, host permissions and file access apply to the [agent](agent.md). Verify mTLS connectivity from every replica. A single agent remains a point of failure even with redundant API servers.

- Configure all three backends as submit hosts with identical `SGE_ROOT`, `SGE_CELL`, client utilities and service account permissions. On each host, run `qstat -xml -u '*'`, `qstat -g c`, `qhost`, `qconf -sm` and `qconf -so` as the service account. Agree separately on permissions for job actions.
- Make the same `$SGE_ROOT/$SGE_CELL/common/accounting` file readable at the same path after a leadership change. Verify that every host sees newly appended lines. With classic spooling, check read access to the `cqueues` and `exec_hosts` directories under the path specified in `common/bootstrap`. Keep the database off the shared accounting volume.
- Schedule the initial import outside peak hours. Measure the impact of a full scan on the Grid Engine file service. Additional backends do not parallelize the import of a single file. Compare the import checkpoint with the byte offset after the last complete line processed and verify that new jobs appear after the initial load.

## PostgreSQL and HA

Provision one PostgreSQL 14+ database with a single writable endpoint and physical standbys of that database. Grant the application permission to create and maintain objects in its schema. HA advisory locks require connections to retain the same server session. Transaction pooling is incompatible with these connections. Set `connect_timeout` in the DSNs. Supply connection files through a secret store.

Use the following common backend settings for two read standbys. Replace the addresses and cluster ID, then add Grid Engine, authentication and [shared HA settings](configuration.md#multiple-replicas).

```sh
export AGEUI_ACCESS_URL=https://ageui.example.org
export AGEUI_HA_ENABLE=true
export AGEUI_METRICS_CLUSTER_ID=production-ge
export AGEUI_METRICS_WRITE=true
export AGEUI_DB_DRIVER=postgres
export AGEUI_DB_POSTGRES_DSN_FILE=/run/secrets/ageui-primary
export AGEUI_DB_HISTORY_READ_DSN_FILE=/run/secrets/ageui-history
export AGEUI_DB_REPORT_DSN_FILE=/run/secrets/ageui-reports
export AGEUI_HISTORY_READ_MODE=prefer-replica
export AGEUI_HISTORY_REPLICA_RETRY_INTERVAL=30s
export AGEUI_PROMETHEUS_ENABLE=true
```

For one standby, omit `AGEUI_DB_HISTORY_READ_DSN_FILE` and keep `prefer-replica` with the report endpoint. PostgreSQL deployments do not require a local history archive directory. Verify that the read endpoints point to servers in recovery. WAL lag or a busy pool can redirect a request to the primary. After a connection failure, the affected pool resumes standby reads once a background probe succeeds.

### Connection budget

The table shows upper bounds with [default history pool limits](configuration.md#postgresql-history-connection-pools) and HA enabled. The fourth process accounts for a temporary overlap when a compatible upgrade starts a new instance before stopping the old one.

| Endpoint | Per backend | 3 processes | 4 processes |
| --- | ---: | ---: | ---: |
| Primary | 44 | 132 | 176 |
| History standby | 7 | 21 | 28 |
| Report standby | 2 | 6 | 8 |
| Shared standby in place of two dedicated standbys | 9 | 27 | 36 |

The primary budget includes 11 history connections, 16 general HA connections, 1 for leader election and 4 each for job actions, metrics, shared links and events. See the [HA implementation](../../backend/ha.go), [default pool limit](../../backend/metrics.go) and [history pools](../../backend/history_pools.go). Actual open connection counts vary within these limits.

For a dedicated database with up to four backend processes, start with a budget of 220 connections on each server, including candidates for promotion to primary. AgeUI accounts for up to 176, leaving 44 for operational access and spare capacity. Check database limits and memory use. Recalculate the budget after changing backend counts or API limits. Raising connection limits alone does not speed up queries.

### Capacity and recovery

1. Import a representative period in an isolated environment. Measure raw record size, database growth including indexes, peak temporary file usage, WAL volume and retention, and the incoming data rate. Repeat with the full dataset. Check monthly partitions, rollup readiness and query planner statistics.
2. Size each server for a planning period such as one year. Add the current database size, projected growth of history and other tables after retention cleanup, peak WAL and temporary file usage, and maintenance space. Divide by 0.7 to keep 30% free. For example, 350 GiB of projected usage requires 500 GiB of capacity. Measure PostgreSQL storage directly before extrapolating from SQLite or accounting file sizes.
3. Agree with the service owner on acceptable data loss (RPO) and recovery time (RTO). The infrastructure team handles primary selection, prevents writes to the former primary and redirects endpoints. AgeUI routes reads and elects an application leader. It cannot promote a PostgreSQL standby.
4. Store backups and archived WAL separately from production volumes. Test restoration on a separate server, including profiles, events, notification preferences and the import checkpoint. Reimporting accounting restores only the history contained in the source records.

## Acceptance tests

The following targets are proposals for review with the service owner. Validate them under load before making performance commitments.

| Scenario | Initial acceptance criterion |
| --- | --- |
| First history page for 30 days, 25 rows | p95 at most 500 ms, excluding the asynchronous total count |
| Completed job details and exact ID search | p95 at most 1 s for each request type |
| Statistics for 30 days | p95 at most 3 s |
| Annual report by queue | API p95 at most 10 s. Measure browser PDF generation separately |
| Backend leader failure | Remaining instances serve API requests, sessions survive, one leader remains after failover and imports have no gaps or duplicates |
| Read standby failure | Requests complete on the primary and reads resume on the standby after it catches up |
| Primary failover | Recovery meets the agreed RTO and RPO. Verify application leader election and import resumption |

- Run cold and warm cache tests with 1, 10 and 50 concurrent users. At each level, run a mixed workload for 30 minutes after warm-up. Vary accounts, date ranges and filters. Include personal jobs and cluster-wide jobs where permitted. Test concurrent reports and deep pagination across several years separately.
- Compare identical workloads with zero, one and two read standbys. Repeat during an active import, with one backend down and with both read standbys offline in the test environment. Record p50, p95, p99, requests per second, errors, HTTP 429 responses and timeouts for each scenario. Include failed requests in the results.
- Collect [per-process metrics](monitoring.md), CPU, RAM, disk latency, WAL volume and replication lag. Compare the rate of increase of `ageui_db_connection_wait_seconds_total` by pool, cache hit rates, standby reads, fallbacks to the primary and `ageui_history_replica_paused`. An increasing cumulative wait counter alone does not establish a database outage.
- Attach measured peaks, spare capacity during failures, growth forecasts, recovery results and the selected server count to the resource request. If SQL or storage is the bottleneck, check query plans, partitions and I/O first. Add backends when measurements show API saturation and sufficient database capacity.
