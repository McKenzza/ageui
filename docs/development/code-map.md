# AgeUI code map

Pick a section and follow the links from an API request to its implementation and related tests. Routes are starting points. See the [API reference](../en/api.md).

[Entry points](#entry-points) · [Access](#access) · [Jobs](#jobs) · [History](#history) · [Cluster](#cluster) · [Notifications](#notifications) · [Storage](#storage) · [Operations](#operations)

## Entry points

- **Backend startup, HTTP dispatch and flags** — [backend/main.go](../../backend/main.go), [backend/config.go](../../backend/config.go), [backend/metrics_config.go](../../backend/metrics_config.go).
- **Frontend server, proxy and page routing** — [frontend/main.go](../../frontend/main.go), [frontend/config.go](../../frontend/config.go), [frontend/errors.go](../../frontend/errors.go), [frontend/security.go](../../frontend/security.go).
- **Navigation, module loading and layout** — [frontend/static/index.html](../../frontend/static/index.html), [frontend/static/cluster-views.js](../../frontend/static/cluster-views.js), [frontend/static/style.css](../../frontend/static/style.css).
- **Translations and placeholders** — [frontend/static/i18n.js](../../frontend/static/i18n.js), [frontend/static/locales](../../frontend/static/locales), [frontend/locales_test.go](../../frontend/locales_test.go).
- **Browser scenarios and fixtures** — [frontend/browser_test.go](../../frontend/browser_test.go), [frontend/testdata/history-browser.js](../../frontend/testdata/history-browser.js), [tests/testdata/grid-engine](../../tests/testdata/grid-engine).

## Access

Follow `requirePermission` and `confirmPermission` to `access.can` in `permissions.go`. The profile exposes `permissionSummary`. The browser uses `can()` to decide what to show. Check object ownership in the handler as well.

| Feature | API | Backend | Frontend | Related Go tests |
| --- | --- | --- | --- | --- |
| Login and provider status | `/api/login`, `/api/auth/status` | [ldap](../../backend/ldap.go), [login_limits](../../backend/login_limits.go), [provider_health](../../backend/provider_health.go) | [login](../../frontend/static/login.js), [auth-status](../../frontend/static/auth-status.js) | [ldap](../../backend/ldap_test.go), [login_limits](../../backend/login_limits_test.go), [provider_health](../../backend/provider_health_test.go) |
| SSO and token renewal | `/api/auth/oidc/login` | [oidc](../../backend/oidc.go), [oidc_config](../../backend/oidc_config.go), [oidc_refresh](../../backend/oidc_refresh.go), [oidc_backchannel](../../backend/oidc_backchannel.go) | [login](../../frontend/static/login.js) | [oidc](../../backend/oidc_test.go) |
| Sessions and logout | `/api/profile/sessions`, `/api/logout` | [sessions](../../backend/sessions.go), [active_sessions](../../backend/active_sessions.go), [ha_sessions](../../backend/ha_sessions.go) | [active-sessions](../../frontend/static/active-sessions.js), [settings](../../frontend/static/settings.js) | [sessions](../../backend/sessions_test.go), [active_sessions](../../backend/active_sessions_test.go) |
| Roles and permissions | `/api/profile` | [grid_roles](../../backend/grid_roles.go), [app_roles](../../backend/app_roles.go), [permission_store](../../backend/permission_store.go), [permissions](../../backend/permissions.go), [profile](../../backend/profile.go) | [permissions](../../frontend/static/permissions.js), [settings](../../frontend/static/settings.js) | [grid_roles](../../backend/grid_roles_test.go), [app_roles](../../backend/app_roles_test.go), [permission_store](../../backend/permission_store_test.go), [permissions](../../backend/permissions_test.go), [profile](../../backend/profile_test.go) |
| System status | `/api/admin/system` | [system](../../backend/system.go) | [system](../../frontend/static/system.js) | [system](../../backend/system_test.go) |
| Audit log | `/api/admin/audit` | [audit](../../backend/audit.go) | [audit](../../frontend/static/audit.js) | [audit](../../backend/audit_test.go) |
| Node checks and queue actions | `/api/admin/actions/preview`, `/api/admin/actions/confirm`, `/api/admin/drain`, `/api/admin/batches` | [queue_state](../../backend/queue_state.go), [admin_batch](../../backend/admin_batch.go), [drain](../../backend/drain.go), [admin_actions](../../backend/admin_actions.go) | [queue-state](../../frontend/static/queue-state.js), [queue-plan](../../frontend/static/queue-plan.js), [node-batch](../../frontend/static/node-batch.js), [admin-actions](../../frontend/static/admin-actions.js) | [admin_actions](../../backend/admin_actions_test.go) |
| Preferences and time zone | `/api/profile` | [profile](../../backend/profile.go), [profile_layout](../../backend/profile_layout.go) | [settings](../../frontend/static/settings.js), [profile-layout](../../frontend/static/profile-layout.js), [time-zone](../../frontend/static/time-zone.js) | [profile](../../backend/profile_test.go) |
| Favorites and saved filters | `/api/profile` | [favorites](../../backend/favorites.go), [filter_sets](../../backend/filter_sets.go) | [favorites](../../frontend/static/favorites.js), [filter-sets](../../frontend/static/filter-sets.js), [filter-state](../../frontend/static/filter-state.js), [filter-picker](../../frontend/static/filter-picker.js) | [profile](../../backend/profile_test.go) |

## Jobs

| Feature | API | Backend | Frontend | Related Go tests |
| --- | --- | --- | --- | --- |
| Active jobs and refresh | `/api/jobs`, `/api/jobs/refresh` | [gridengine](../../backend/gridengine.go), [jobs](../../backend/jobs.go) | [jobs](../../frontend/static/jobs.js), [job-sort](../../frontend/static/job-sort.js), [job-timestamp](../../frontend/static/job-timestamp.js) | [gridengine](../../backend/gridengine_test.go), [jobs](../../backend/jobs_test.go) |
| Details and wait time | `/api/jobs/{id}` | [job_details](../../backend/job_details.go), [job_waiting](../../backend/job_waiting.go) | [jobs](../../frontend/static/jobs.js), [job-detail-context](../../frontend/static/job-detail-context.js), [job-binding](../../frontend/static/job-binding.js), [job-waiting](../../frontend/static/job-waiting.js) | [job_details](../../backend/job_details_test.go), [job_waiting](../../backend/job_waiting_test.go) |
| Job actions | `/api/jobs/{id}/actions` | [job_actions](../../backend/job_actions.go) | [job-actions](../../frontend/static/job-actions.js) | [job_actions](../../backend/job_actions_test.go) |
| Shared links | `/api/job-shares`, `/api/job-shares/resolve` | [job_shares](../../backend/job_shares.go), [job_share_store](../../backend/job_share_store.go) | [job-share-controls](../../frontend/static/job-share-controls.js), [job-share-link](../../frontend/static/job-share-link.js), [shared-job](../../frontend/static/shared-job.js) | [job_shares](../../backend/job_shares_test.go) |
| Global search | `/api/search` | [search](../../backend/search.go) | [global-search](../../frontend/static/global-search.js), [search-query](../../frontend/static/search-query.js), [search-memory](../../frontend/static/search-memory.js), [recent-views](../../frontend/static/recent-views.js) | [history_archive](../../backend/history_archive_test.go), [history_pools](../../backend/history_pools_test.go) |

## History

Start at `parseAccountingRecord` in `history.go`. For missing results compare `accountingIndex.page` with `historyArchive.page` in `history_archive_read.go`. Check `parseHistoryFilters` and `applyHistoryFilters` together.

| Feature | API | Backend | Frontend | Related Go tests |
| --- | --- | --- | --- | --- |
| Accounting import | `/api/jobs/history/import` | [history](../../backend/history.go), [history_index](../../backend/history_index.go), [history_archive](../../backend/history_archive.go), [history_recovery](../../backend/history_recovery.go) | [history](../../frontend/static/history.js) | [history](../../backend/history_test.go), [history_index](../../backend/history_index_test.go), [history_archive](../../backend/history_archive_test.go), [history_recovery](../../backend/history_recovery_test.go) |
| Pages and filters | `/api/jobs/history` | [history](../../backend/history.go), [history_archive_read](../../backend/history_archive_read.go), [history_sort](../../backend/history_sort.go), [history_options](../../backend/history_options.go) | [history](../../frontend/static/history.js), [history-pickers](../../frontend/static/history-pickers.js), [date-range-calendar](../../frontend/static/date-range-calendar.js) | [history](../../backend/history_test.go), [history_archive](../../backend/history_archive_test.go) |
| Completed job details | `/api/jobs/history/{id}` | [history_details](../../backend/history_details.go), [history_archive_read](../../backend/history_archive_read.go) | [history](../../frontend/static/history.js), [job-detail-context](../../frontend/static/job-detail-context.js) | [history_details](../../backend/history_details_test.go) |
| Counters and charts | `/api/jobs/history` | [history_stats](../../backend/history_stats.go), [history_summary](../../backend/history_summary.go), [history_timeline](../../backend/history_timeline.go), [history_cache](../../backend/history_cache.go) | [history-charts](../../frontend/static/history-charts.js) | [history_stats](../../backend/history_stats_test.go), [history_summary](../../backend/history_summary_test.go), [history_cache](../../backend/history_cache_test.go) |
| Reports and PDF | `/api/jobs/history/report` | [history_report](../../backend/history_report.go), [history_report_cache](../../backend/history_report_cache.go), [history_rollup_read](../../backend/history_rollup_read.go) | [reports](../../frontend/static/reports.js), [report-series](../../frontend/static/report-series.js), [execution-report](../../frontend/static/execution-report.js), [report-pdf](../../frontend/static/report-pdf.js), [pdf-options](../../frontend/static/pdf-options.js), [pdf-page](../../frontend/static/pdf-page.js) | [history_rollup](../../backend/history_rollup_test.go) |

## Cluster

| Feature | API | Backend | Frontend | Related Go tests |
| --- | --- | --- | --- | --- |
| Overview | `/api/jobs`, `/api/jobs/history`, `/api/metrics/history` | [jobs](../../backend/jobs.go), [metrics_history](../../backend/metrics_history.go) | [overview](../../frontend/static/overview.js), [overview-jobs](../../frontend/static/overview-jobs.js), [overview-queues](../../frontend/static/overview-queues.js), [overview-events](../../frontend/static/overview-events.js), [cluster-load](../../frontend/static/cluster-load.js) | [jobs](../../backend/jobs_test.go), [metrics](../../backend/metrics_test.go) |
| Nodes and topology | `/api/nodes`, `/api/nodes/status`, `/api/nodes/topology` | [node_status](../../backend/node_status.go), [node_topology](../../backend/node_topology.go) | [cluster-views](../../frontend/static/cluster-views.js), [node-cards](../../frontend/static/node-cards.js), [node-topology](../../frontend/static/node-topology.js), [cpu-topology](../../frontend/static/cpu-topology.js) | [node_status](../../backend/node_status_test.go) |
| Node comparison | `/api/metrics/history` | [metrics_history](../../backend/metrics_history.go), [utilization_history](../../backend/utilization_history.go) | [node-selection](../../frontend/static/node-selection.js), [node-comparison](../../frontend/static/node-comparison.js), [node-sparklines](../../frontend/static/node-sparklines.js), [node-utilization](../../frontend/static/node-utilization.js) | [metrics](../../backend/metrics_test.go) |
| Queues and hosts | `/api/queues`, `/api/queues/hosts`, `/api/queues/config`, `/api/queues/usage` | [queues](../../backend/queues.go), [queue_hosts](../../backend/queue_hosts.go), [queue_config](../../backend/queue_config.go), [queue_usage](../../backend/queue_usage.go), [queue_resources](../../backend/queue_resources.go) | [cluster-views](../../frontend/static/cluster-views.js), [queue-details](../../frontend/static/queue-details.js), [queue-config](../../frontend/static/queue-config.js) | [queue_config](../../backend/queue_config_test.go), [queues](../../backend/queues_test.go), [queue_usage](../../backend/queue_usage_test.go), [queue_memory](../../backend/queue_memory_test.go) |
| Utilization charts | `/api/metrics/history` | [metrics_history](../../backend/metrics_history.go), [queue_jobs_history](../../backend/queue_jobs_history.go), [utilization_history](../../backend/utilization_history.go) | [queue-slot-chart](../../frontend/static/queue-slot-chart.js), [utilization-history](../../frontend/static/utilization-history.js), [utilization-chart](../../frontend/static/utilization-chart.js), [chart-zoom](../../frontend/static/chart-zoom.js), [usage-bands](../../frontend/static/usage-bands.js) | [metrics](../../backend/metrics_test.go) |
| Events and incidents | `/api/events` | [events](../../backend/events.go), [event_context](../../backend/event_context.go), [incidents](../../backend/incidents.go) | [events](../../frontend/static/events.js), [event-types](../../frontend/static/event-types.js), [event-load](../../frontend/static/event-load.js), [chart-events](../../frontend/static/chart-events.js) | [events](../../backend/events_test.go) |

## Notifications

| Feature | API | Backend | Frontend | Related Go tests |
| --- | --- | --- | --- | --- |
| Inbox and grouping | `/api/notifications` | [inbox](../../backend/inbox.go), [inbox_groups](../../backend/inbox_groups.go), [inbox_jobs](../../backend/inbox_jobs.go) | [inbox](../../frontend/static/inbox.js) | [inbox](../../backend/inbox_test.go), [notification_groups](../../backend/notification_groups_test.go) |
| Subscriptions | `/api/job-watches` | [job_watches](../../backend/job_watches.go), [job_notifications](../../backend/job_notifications.go), [notification_arrays](../../backend/notification_arrays.go) | [job-watch](../../frontend/static/job-watch.js) | [job_watches](../../backend/job_watches_test.go), [job_notifications](../../backend/job_notifications_test.go) |
| Favorites and service notices | `/api/notifications` | [favorite_notifications](../../backend/favorite_notifications.go), [system_notices](../../backend/system_notices.go) | [inbox](../../frontend/static/inbox.js), [settings](../../frontend/static/settings.js) | [favorite_notifications](../../backend/favorite_notifications_test.go), [system_notices](../../backend/system_notices_test.go) |
| Email and delivery | `/api/profile/email/status`, `/api/profile/email/test` | [email](../../backend/email.go), [email_template](../../backend/email_template.go), [smtp_health](../../backend/smtp_health.go), [notification_queue](../../backend/notification_queue.go), [notification_content](../../backend/notification_content.go), [notification_cleanup](../../backend/notification_cleanup.go) | [settings](../../frontend/static/settings.js) | [email](../../backend/email_test.go), [email_template](../../backend/email_template_test.go), [notification_queue](../../backend/notification_queue_test.go), [notification_content](../../backend/notification_content_test.go), [notification_cleanup](../../backend/notification_cleanup_test.go) |

## Storage

- **Store initialization and worker election** — [backend/ha.go](../../backend/ha.go), [backend/ha_snapshot.go](../../backend/ha_snapshot.go), [tests/ha_test.go](../../tests/ha_test.go).
- **PostgreSQL import, partitioning and migrations** — [backend/history_postgres.go](../../backend/history_postgres.go), [backend/history_batch_postgres.go](../../backend/history_batch_postgres.go), [backend/history_partitions.go](../../backend/history_partitions.go), [backend/migrations](../../backend/migrations), [backend/history_postgres_test.go](../../backend/history_postgres_test.go).
- **Read pools and replica tests** — [backend/history_pools.go](../../backend/history_pools.go), [backend/history_pools_test.go](../../backend/history_pools_test.go).
- **Rollups and maintenance** — [backend/history_rollup.go](../../backend/history_rollup.go), [backend/history_maintenance.go](../../backend/history_maintenance.go), [backend/history_maintenance_test.go](../../backend/history_maintenance_test.go).

## Operations

- **Collection and retention** — [backend/metrics.go](../../backend/metrics.go), [backend/metrics_collect.go](../../backend/metrics_collect.go), [backend/metrics_rollup.go](../../backend/metrics_rollup.go).
- **Health, Prometheus and dashboards** — [internal/health](../../internal/health), [backend/health_test.go](../../backend/health_test.go), [backend/monitoring.go](../../backend/monitoring.go), [internal/monitoring](../../internal/monitoring), [monitoring](../../monitoring).
- **Local checks and CI** — [scripts/README.md](../../scripts/README.md), [Makefile](../../Makefile), [.github/workflows/security.yml](../../.github/workflows/security.yml), [.gitlab-ci.yml](../../.gitlab-ci.yml).
- **Build version and release notes** — [internal/buildinfo](../../internal/buildinfo), [frontend/static/changelog.html](../../frontend/static/changelog.html).
