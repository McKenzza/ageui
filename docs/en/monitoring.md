# Monitoring AgeUI

[Documentation](README.md) · [На русском](../ru/monitoring.md)

[Grafana dashboard](../../monitoring/ageui.json) · [Alert rules](../../monitoring/ageui.rules.yml) · [Metric reference](configuration.md#prometheus)

## Connect Prometheus

1. Set `--prometheus-enable` on each backend and frontend instance. The default HTTP endpoints are `127.0.0.1:9091/metrics` and `127.0.0.1:9092/metrics`, respectively.
2. For a local deployment run `prometheus --config.file=monitoring/prometheus.yml` from the repository root. For an existing installation merge the jobs from the [example](../../monitoring/prometheus.yml) into `scrape_configs`, copy `ageui.rules.yml` next to the Prometheus configuration and include it in `rule_files`. Keep the job names for the `AgeUIInstanceDown` rule.
3. Run `promtool check config /path/to/prometheus.yml` and reload the configuration. Check that each address appears as UP under Targets. Query `ageui_build_info` and verify one series per process.

When Prometheus runs on another host or in a separate container, set `--prometheus-listen` to an internal interface it can reach. The metrics listener has no TLS or authentication. Restrict access to the monitoring network.

### Grid Engine agents

Enable the separate HTTP listener on each agent with `--prometheus-enable` or `AGEUI_PROMETHEUS_ENABLE=true`. The default address is `127.0.0.1:9093`. Set `--prometheus-listen` or `AGEUI_PROMETHEUS_LISTEN` to change it. Add each address to the empty `ageui-agent` target list in the example. Keep this unauthenticated port private. The agent's mTLS port only serves the service protocol.

When enabled, the agent checks its dependencies immediately and every 30 seconds. Each check occupies one available command slot and runs `qstat -help` and `qconf -sm` when available. A full command pool skips that poll. After 90 seconds without a successful readiness check, `ageui_ready` drops to zero. Scrapes read cached results and calculate elapsed time without invoking clients. Standby agents keep the readiness probe even with export disabled. Active collection runs independently of export.

Agent series carry `cluster`, `cell` and `agent`. Assign distinct stable agent IDs. Prometheus adds `job` and `instance`.

| Metric with prefix `ageui_agent_` | Meaning |
| --- | --- |
| `command_duration_seconds`, `command_errors_total` | Execution histogram and failures by fixed operation name, including diagnostic commands. Arguments, users and job IDs are excluded. |
| `qmaster_up`, `last_success_timestamp_seconds` | Latest background qmaster result and last successful contact as Unix time. Zero timestamp means no success yet. |
| `snapshot_timestamp_seconds`, `snapshot_age_seconds` | In active mode, time of the last successful publication for each of the [seven sources](agent.md#background-collection). In passive and standby modes, time of the last successful full command (`jobs` for all users, `nodes`, `usage`) before backend parsing. Before first success the timestamp is zero and age is NaN. |
| `certificate_remaining_seconds` | Seconds left for the loaded server leaf or the most recently observed backend leaf (`role` is `server` or `client`). Client lifetime is NaN before a verified request. |

In `coordinated` mode `ageui_agent_collector_active` is 1 on the holder and 0 on reserves. Check the sum by cluster and cell, allowing for scrape delay.

The Grafana **Grid Engine agents** row includes two cluster-wide panels independent of instance filters. `ageui_cluster:qmaster_up` counts a cluster and cell as reachable if at least one observer has a successful current result under 90 seconds old. `ageui_cluster:snapshot_age_seconds` uses the freshest successful timestamp per source. Never sum observers of the same state. An active source sets `ageui_agent_snapshot_stale` to 1 before first success, after failure or after twice its interval. A warning fires when all active observers report stale for one minute. Without active observers, the warning uses a 180-second threshold on previously observed sources for one minute. A deliberately idle on-demand installation can silence this alert. Check `AgeUIInstanceDown` for unreachable agents, including loss of all targets.

For active agents with buffering, Grafana shows reserved capacity (`ageui_agent_buffer_bytes / ageui_agent_buffer_limit_bytes`) and increases in `ageui_agent_buffer_lost_records_total`. The process counter includes eviction, expiry and failed writes. The separate `ageui_agent_buffer_evicted_records_total` line shows only capacity evictions. Check disk space and database connectivity when losses increase. Compare loss times with gaps in history.

With journaling enabled, `ageui_agent_accounting_lag_bytes` measures outstanding source bytes at the latest read, including a partial line. `ageui_agent_accounting_pending_bytes` measures journal bytes after the latest acknowledgement by `consumer` (archive, inbox, mail), NaN before the first confirmation. `ageui_agent_accounting_rotations_total` counts segment changes since startup. If `ageui_agent_accounting_last_success_timestamp_seconds` stops advancing, check source access, journal size, disk space and agent logs. Zero means no completed pass.

### Multiple replicas

Scrape each process directly. A load balancer can mix per-process counters and hide leadership changes. Use the same `--metrics-cluster-id` across replicas and distinct IDs for independent clusters. For two servers replace the example scrape jobs with the following configuration.

```yaml
scrape_configs:
  - job_name: ageui-backend
    static_configs:
      - targets: ["api-1:9091", "api-2:9091"]
  - job_name: ageui-frontend
    static_configs:
      - targets: ["web-1:9092", "web-2:9092"]
```

### PostgreSQL history maintenance

With monitoring enabled each backend samples PostgreSQL every minute in the background. Scrapes read cached values. Check `ageui_history_postgres_sample_success` for the latest attempt and `ageui_history_postgres_sample_timestamp_seconds` for the last successful sample.

- `ageui_history_table_bytes`, `ageui_history_index_bytes` and `ageui_history_partitions` report data size, index size and partition count per table across all months and clusters. Avoid summing instances sharing a database.
- `ageui_history_last_analyze_timestamp_seconds` tracks the last successful AgeUI ANALYZE separately for history and rollups.
- `ageui_history_rollup_ready` tracks rollup readiness. `ageui_history_rollup_pending_hours` counts hourly intervals awaiting recalculation. `ageui_history_rollup_lag_seconds` measures time since the oldest pending item was first queued. For pre-existing items the clock starts at schema upgrade.
- `ageui_db_query_duration_seconds` includes pool wait and decoding. Maintenance operations include `history_prepare_partitions`, `history_analyze_history` and `history_analyze_rollup`.

The `AgeUIHistoryRollupsStalled` and `AgeUIHistoryPostgresSampleFailed` rules flag prolonged waits with unchanged queue depth and persistent sampling failures respectively.

### PostgreSQL history pools

Compare `ageui_db_connections_in_use`, `ageui_db_connections_max` and `ageui_db_connection_wait_seconds_total` by `pool` for `history`, `history_stats`, `history_reports`, `history_workers` and optionally `history_replica`. When a standby is configured, `ageui_history_report_fallbacks_total` counts reports redirected to the primary.

`ageui_history_replica_paused` tracks each standby pool. A value of `1` routes reads directly to the primary until a background probe succeeds. A value of `0` permits standby reads subject to a freshness check on each request. The `ageui_history_*_fallbacks_total` counters include requests during a pause. `ageui_history_report_replica_reads_total` counts successful report reads from the standby.

The `history_replica_stats` pool serves history statistics. `ageui_history_stats_replica_reads_total` counts successful standby calculations and `ageui_history_stats_fallbacks_total` counts redirects to the primary. Cache hits do not increment either counter.

The `history_replica_pages` pool serves history pages, job cards and search. `ageui_history_pages_replica_reads_total` counts successful standby reads and `ageui_history_pages_fallbacks_total` counts retries on the primary. Neither counter includes global search or job details.

Use `ageui_history_search_replica_reads_total` and `ageui_history_search_fallbacks_total` for completed job searches. Use `ageui_history_details_replica_reads_total` and `ageui_history_details_fallbacks_total` for job cards, including shared views. A card read counts once across all execution batches. Cache hits are excluded.

### History cache

`ageui_history_cache_requests_total` labels lookups by data type (`kind`) and outcome (`result`). Outcomes are `hit` for a ready response, `miss` for a new calculation, `shared` for joining a running calculation and `bypass` when all slots are in flight. Per backend, `ageui_history_cache_bytes` measures retained response buffers and `ageui_history_cache_entries` counts retained results. `ageui_history_cache_evictions_total` counts evictions and expired entries removed.

Five-minute hit ratio by data type

```promql
sum by (cluster, kind) (rate(ageui_history_cache_requests_total{result="hit"}[5m]))
/
sum by (cluster, kind) (rate(ageui_history_cache_requests_total[5m]))
```

## Grafana

Add a Prometheus data source reachable from the Grafana server. For both processes on the same host use `http://127.0.0.1:9090`. Set the scrape interval to 15 seconds or match your Prometheus configuration.

Under **Dashboards → New → Import** upload `monitoring/ageui.json`. Open **AgeUI · Operations** and use the top selectors to choose the data source, job and instances. The dashboard defaults to six hours with a 30-second refresh interval.

Panels cover service health, HTTP, process resources, HA, databases, Grid Engine, history imports and security. Disabled features and counters without events can show **No data**. HA replicas share cluster snapshots and session counts. Read accounting file size and import offset from the current leader.

## Alerts

Prometheus evaluates the rules. For notifications, connect your Alertmanager through the Prometheus `alerting` section and configure routes for `severity=critical` and `severity=warning`. Without Alertmanager, rule states remain visible on the Prometheus Alerts page.

| Severity | Default conditions |
| --- | --- |
| Critical | Scrape failure, instance unready, database pool down or HA leader count different from one for a minute |
| Warning | HTTP 5xx exceeds 5% with at least five errors over five minutes, sustained for three minutes |
| Warning | HA sync older than 30 seconds for a minute, or a fenced write |
| Warning | Grid Engine snapshot missing, stale or older than three minutes for two minutes |
| Warning | Import error, rejected accounting records or no progress over ten minutes with a backlog above 1 MiB |
| Warning | At least three LDAP errors, 20 origin rejections or 20 throttled logins over five minutes |
| Warning | HTTPS certificate expired or expiring within 14 days for five minutes |

Tune thresholds in `ageui.rules.yml` for your workload. The certificate check covers HTTPS served by AgeUI itself. Monitor external load balancer certificates separately. Run `make monitoring-test` with `promtool` and Python 3 to validate configuration, alert scenarios and dashboard queries.

## LDAP and SSO availability

Hover over or tap a dot on the sign-in page or in the footer for check details. Green indicates success, yellow indicates a response taking at least one second or data older than two minutes, red indicates failure and grey indicates no result yet.

The backend probes LDAP Root DSE and OIDC Discovery every minute with a five-second timeout. An access denial for anonymous reads can confirm LDAP connectivity. Probes use no password and cannot guarantee successful sign-in. Status changes appear in the event feed and do not block sign-in or affect healthz or readyz.

In HA the leader probes providers and shares results through cluster snapshots. Metrics labelled by `provider` include `ageui_auth_provider_up` (1 for fresh successful checks), `ageui_auth_provider_latency_seconds`, `ageui_auth_provider_last_check_timestamp_seconds` and the per-instance counter `ageui_auth_provider_check_errors_total`.

## Email and notification delivery

When SMTP is enabled, the backend checks connectivity every minute with configured TLS and authentication followed by SMTP NOOP. This sends no mail. The timeout is 5 seconds. Checks taking at least 1 second are slow and results older than 2 minutes are stale. The Settings → Email indicator works without Prometheus. SMTP failures do not change readiness.

In HA the leader probes SMTP and shares results through cluster snapshots. For shared queue state select the instance with `ageui_smtp_monitor_active == 1` and `ageui_email_queue_sample_success == 1`. Queue sampling runs every 15 seconds with Prometheus enabled. Delivery counters are per instance.

| Metrics | Meaning |
|---|---|
| `ageui_smtp_enabled`, `ageui_smtp_up`, `ageui_smtp_latency_seconds` | Configuration, fresh successful check and check duration |
| `ageui_smtp_tls_certificate_expiry_timestamp_seconds` | Leaf certificate expiry in Unix seconds, zero if unavailable |
| `ageui_email_sent_total`, `ageui_email_failed_total`, `ageui_email_retries_total` | SMTP acceptance, final failure and retries. The first two include test mail |
| `ageui_email_delivery_duration_seconds` | Histogram of attempt durations |
| `ageui_email_last_success_timestamp_seconds`, `ageui_email_last_failure_timestamp_seconds` | Last successful and failed attempts including transient failures |
| `ageui_email_queue_size`, `ageui_email_queue_pending`, `ageui_email_queue_processing`, `ageui_email_queue_retry` | Total, awaiting first attempt, leased and awaiting retry |
| `ageui_email_queue_oldest_age_seconds`, `ageui_email_queue_expired_total`, `ageui_email_queue_sent_total` | Oldest message age, expired discards and SMTP acceptances from the queue |
| `ageui_email_errors_total{operation,reason}` | Probe, test, delivery and queue errors |

Reasons are limited to `dns_error`, `connection_refused`, `timeout`, `connection_error`, `tls_error`, `auth_failed`, `recipient_rejected`, `temporary_failure`, `permanent_failure` and `database_error`. Labels exclude addresses and server replies.

The [rules](../../monitoring/ageui.rules.yml) include `AgeUISMTPDown` (5 minutes), `AgeUIEmailQueueBacklog` (over 100 messages), `AgeUIEmailDeliveryDelayed` (over 15 minutes), `AgeUIEmailDeliveryFailed` (final failure in 10 minutes), `AgeUISMTPCertificateExpiring` (under 14 days) and `AgeUIEmailQueueStalled` (queue growth without successful queued delivery in 10 minutes and oldest message at least 10 minutes old). Profile test messages cannot mask a stalled queue.

## Notification center

With inbox storage enabled the backend exposes metrics prefixed with `ageui_notifications_`. Six Inbox panels in Grafana show processing health without user or object names.

- `created_total`, `read_total`, `aggregated_total`, `suppressed_total` and `cleanup_total` count new entries, reads, merged events, transient problems cleared before confirmation and removed entries. Counters are local to each instance.
- `worker_active` identifies the active worker. Use `unread` and `incidents_active` only from the active worker with `sample_success=1`. Incidents are counted per subscription.
- `delay_seconds` measures the age of the oldest matching job completion per batch. `cleanup_duration_seconds` measures cleanup runtime.
- `errors_total{operation}` separates failures by operation. Check `last_poll_timestamp_seconds`, `last_cleanup_timestamp_seconds` and `cleanup_interval_seconds` for worker progress.

`AgeUINotificationsWorkerStalled`, `AgeUINotificationsSampleFailed` and `AgeUINotificationsCleanupOverdue` check the active instance. Check database connectivity and worker logs for missed polls, samples or cleanups. `AgeUINotificationsErrors` reports errors in the last ten minutes. `AgeUINotificationsDelayed` reports delays above 120 seconds during that window. Check accounting availability and freshness when delayed.
