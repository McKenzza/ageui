# Grid Engine UI

[Документация на русском](docs/ru/README.md)

A web interface for Grid Engine users with OpenLDAP and [OpenID Connect sign-in](docs/en/oidc.md).

- **Jobs** shows the signed-in user's active jobs and completed job history with search, filters, and execution details. Enable `-jobs-visibility all` on the backend to also list active and completed jobs from other users. With `--admin-actions --admin-job-actions --jobs-visibility=all`, operators and managers can set and release operator holds, suspend, resume or reschedule individual jobs from **Actions**. For waiting jobs, **Change priority** opens the editor in the job card. With SQLite or PostgreSQL, cancelling another user’s job requires a reason that AgeUI sends to the owner. For arrays, select one task, a range or the entire array before confirming. With the database and audit enabled, operators can preview a bulk action on up to 64 jobs and review each outcome in batch history.
- **Queues** shows used and configured slots, as well as slot utilization, for each cluster queue.
- **Nodes** lists the execution hosts configured in Grid Engine.
- **Reports** shows jobs, execution records, run hours and CPU hours by period and queue. With history archiving enabled, select **Generate report** in History or open **Reports**. Both views support selecting multiple queues and nodes. Generating a report from personal history carries over those selections. Cluster history also supports selecting multiple owners. **Download PDF** opens the template and section picker.

Press **Ctrl+K** (**⌘K** on macOS) or select the magnifier to search your active and completed jobs, nodes and queues across tabs. Use ↑/↓ and Enter to open a card, Esc to close. History matches a numeric job ID exactly across available records. Text matches job names, queues and hosts over the last 30 days. Select **All time** to widen the search. Until the archive is ready, only the configured accounting tail is searched.

In global search, type `>` or click the **>** button to see quick actions. Use ↑/↓ and Enter or click a command. Open a tab with `>nodes`, `>events` or `>reports`. Use `>theme` to switch themes and `>settings` to open your settings. On the current tab, `>reset` clears filters and `>refresh` updates data. On Reports, refreshing runs the report with the current filters.

Search highlights matching text and counts results per group. A **+** indicates that more records may be available. Copy the job ID or full object name with the copy button. When a group has no direct matches, names and quick actions allow one typo from four characters and two from eight. Russian and English keyboard layouts are also checked. Job IDs, operators, historical jobs and events use regular matching.

Use ★ next to a query to pin it in this browser for your user and cluster. Open search with an empty input to reuse pinned queries and the last ten searches that opened a result in this tab. Clearing recent searches keeps pins. Selecting a saved query restores it without executing an action.

Open search with an empty query for favorite nodes and queues, recently viewed cards and saved filters. Select a filter to switch to its tab and apply it. The clock shows up to 10 recent cards in this browser tab, scoped to your account and cluster. You can clear the list there. Signing out clears it automatically.

Type `?` for examples and press Tab to complete a prefix or value. Combine conditions with spaces. Remove one with ×. Numeric comparisons accept `=`, `!=`, `>`, `>=`, `<` and `<=`.

| Example | Matches |
| --- | --- |
| `job: status:running slots:>=8` | Running jobs with at least eight slots. Other statuses include pending, held, suspended, error, deleting and unknown. |
| `history: result:error days:7 queue:batch.q` | Failed jobs in the last seven days. Use `result:success` for successful jobs. |
| `node: queue:all.q free:>=32 mem_free:>=256G cpu:<50` | Hosts with at least 32 free slots in all.q, 256 GiB of free memory and CPU below 50%. |
| `node:limited arch:lx-amd64` | Limited hosts by architecture. Other options include `node:up`, `node:down` and `node:free`. |
| `ram:>85 swap:>0 la:>10 ram_total:>=1T` | RAM and swap utilization in percent, load average and total RAM. |
| `gpu:>=2 versionOS:8` | Configured extra complexes. Use `extra.ram:` for a complex sharing a built-in name. |
| `queue:gpu`, `filter:GPU`, `event:node-c03` | Find a queue, a saved filter or events on a host. |
| `event:error node:c03 days:30` | Host errors over 30 days. Other levels include `event:warning`, `event:info` and `event:recovery`. |
| `event:slots queue:all.q`, `event:load`, `event:active` | Queue slot changes, load alarms and problems without a recovery in the loaded events. |
| `problem:` | Group current diagnostics by active jobs, nodes and queues. Select a result to inspect its details. |
| `problem:cpu`, `problem:ram` | Nodes at or above 90% CPU or RAM usage in the latest available snapshot. |
| `problem:queue`, `problem:queue node-c03` | Queues with non-normal instance states, including administrative disables. Optionally narrow by queue or host name. |
| `problem:jobs`, `problem:waiting` | Your active jobs in error or pending for at least one hour since submission. Waiting excludes held and deleting jobs and jobs with no known submission time. |
| `problem:swap`, `problem:load` | At least 90% swap used or LA at least equal to the logical processor count. |
| `problem:offline`, `problem:slots` | A queue instance reports `u`, or all enabled instances have known slot counts and no free slots after reservations. |
| `problem:held`, `problem:failed days:7` | Your held jobs or jobs that failed during the specified period (seven days by default). |
| `node:node-c*`, `node:node-c[01-10]` | Name wildcard or inclusive numeric range with zero padding. |
| `cpu:70..90`, `slots:4..16 !status:running` | Inclusive bounds. The second query excludes running jobs. |
| `queue:all.q,gpu.q`, `problem:cpu queue:all.q` | Multiple queues or CPU checks restricted to hosts serving a queue. |

Open **Diagnostic thresholds** in `problem:` results to adjust CPU, RAM, swap, load per logical processor and waiting time in minutes. These settings apply to search only and persist in this browser per cluster and user. Name wildcards and lists apply to live snapshots. Diagnostics skip stale snapshots and flag missing data. Only an explicit `problem:failed` query searches completed jobs.

Event search covers the last seven calendar days in your profile time zone. Use `days:N` to change the period. Select a result to expand the incident in the feed. Show more loads older records in batches of up to 500. Related transitions are grouped as pages arrive. Without a database only the latest 500 events are available.

`free:` uses the largest free count on a single enabled queue instance, optionally restricted to an exact queue name. It subtracts used and reported reserved slots, excludes stale snapshots and does not guarantee scheduling. `mem_free` uses the reported value, falling back to `m_mem_free`. Missing metrics do not match comparisons.

In **Nodes** and **Queues**, click ☆ to pin an item at the top or ★ to unpin it. Filters still apply to all items. Pinned and unpinned items follow the selected sort order within each group. Resetting filters preserves favorites. SQLite and PostgreSQL store favorites per cluster and user. Without a database the browser stores favorites per user.

Use the bookmark next to Reset to save the current filters separately for active jobs, history, queues, nodes, events and reports. Click a name to apply it, ☆ to set a default or ⋮ to rename, replace or delete it. Click the active name again or use Reset to clear the selection. This keeps the saved set and node card metrics. Reloading the same browser tab respects the reset even if a default is configured. Relative periods are recalculated on use. Reports still require **Show report**. Defaults apply on a fresh page when no session state has been restored. With a database, sets follow your profile across devices. Otherwise they stay in the current browser for that user and cluster.

Enable **Settings → Compact cards and tables** to reduce spacing in node and queue cards and table rows. The heatmap keeps its own cell size. AgeUI saves the choice per cluster and user in the profile database, or in this browser when the database is disabled.

In **Settings → Color thresholds**, set the yellow and red thresholds for percentage meters, heatmaps and charts. Enter whole percentages from 1 to 100, with yellow below red. Click **Apply** to save them for your account in this browser. Search diagnostics and Grid Engine limits are independent.

In **Nodes**, switch between cards, a sortable table and a heatmap without losing filters or selection. The heatmap shows CPU, RAM, swap, slot usage or load average divided by logical CPU count. By default, yellow starts at 70% and red at 90%. Gray indicates missing or stale data and stripes indicate unavailable hosts. Choose a cell size, hover for details or click to open a host. The tab remembers your view and heatmap settings on reload.

Use **Group by** in any node view to group by queue, architecture, status or a configured extra resource. Click a group heading to collapse it. Hosts in several queues appear under each queue with its own slot counts, but selection and cluster totals count each host once. The tab remembers the grouping on reload.

In node views, ↑ and ↓ compare the displayed utilization or load average with the previous snapshot received in this tab. Hover over an arrow to see both values. Slot utilization uses the same queue filter for both snapshots.

Select nodes and click **Compare CPU** or **Compare RAM**. In separate mode, the table below the chart shows average, peak and last utilization for each node on the current page. Zooming recalculates those values from the visible points. The average divides total usage by total capacity, weighting each point by its sample count. Missing history appears as a dash. Architecture, logical processors, CPU, RAM, slots and load average come from the latest snapshot.

Enable **Events** on node and queue history charts to see changes during the selected period. Hover over, focus, or tap a marker for details. Nearby events share a marker until you zoom in. The chart checks up to 2,500 recent cluster events in the period and indicates when coverage is limited.

Drag horizontally across a resource history or event chart to zoom in on a time interval. Drag again to narrow the interval, or press Esc during a drag to cancel. Double-click the plot or click **Reset zoom** to restore the full period. Zoom uses the loaded samples at their original resolution.

CPU and RAM sparklines on visible node cards show the past hour on a 0–100% scale. By default, segments turn amber at 70% and red at 90%. The upper border reflects current usage. Gaps indicate missing samples. If history is unavailable, the cards still show current readings.

Click **Events** in a node or queue card to see events for that object, including its queue instances. The date range and grouping stay in effect. The shortcut clears the type and text filters and turns off active problems only. Click × beside the object name to remove the restriction.

In **Nodes**, select hosts from the node name list or use the checkboxes on cards. Paste comma-separated exact names and press Enter to select matches. Ctrl-click (⌘-click on macOS) toggles a host and Shift-click selects a range in the current order. A regular click opens details. Enable **Show selected only** to hide other cards. Resource totals, CPU and RAM comparisons and the Events shortcut use selected hosts matching the active filters. The selection survives a tab reload.

Choose **Time zone** in the user menu. AgeUI defaults to the browser’s time zone. The page reloads after a change. Calendars, details, events, charts and reports use the selected zone. With SQLite or PostgreSQL the preference follows the user across devices on the same cluster. Without a database each browser stores a separate choice for each user.

Select day, week (starting Monday) or month to plot jobs, runtime and CPU hours across queues. CSV contains one row per period and queue with times in seconds and optional statistics. Detailed statistics reads matching archive records and supports up to 250,000 executions per request. Narrow the date range if a large report times out. CPU efficiency is total CPU time divided by total slot time for executions with both values. Wait is measured from submission to each start, including prior attempts.

The execution PDF includes recorded memory, I/O, requested resources, CPU binding and completion codes when available. Check the submission command and working directory for sensitive information before sharing the PDF.

In a completed job card, select **Generate report · PDF** for the latest run or choose an individual retry or array task under **Execution records**. The report includes timestamps in the profile time zone, job CPU time from accounting and charts covering the run plus five minutes on either side. CPU, RAM and load average reflect the entire node. Used slots refer to the job queue on that node. Charts require retained node measurements for the period (`--metrics-write`). Gaps indicate missing observations.

The diagnostics page plots swap usage, load average per processor and queue slot occupancy where available. It lists node and queue instance events from five minutes before the run through five minutes after it. Blue rows fall within the run. Swap history starts when an updated backend collects both swap values.

### PDF options

Choose Full, Brief, Performance, For sharing or Custom for both report types. Individual runs also offer Diagnostics. Detailed statistics are available in the summary PDF when calculated for the report. You can remember the selection in this browser separately for each report type. Including the submission command and working directory requires explicit selection for each export.

For sharing hides the user, cluster, job identifiers, hosts, queues, filters, queue table, events, bindings and accounting section. Dates, times and metric values remain visible. Review the document before sharing.

The browser generates searchable PDF files with vector charts. PDFKit and fonts load from the AgeUI frontend on export. Each footer includes the generation time in the profile time zone, page number, build version and, when permitted, the user and cluster (`AGEUI_METRICS_CLUSTER_ID`, defaulting to the Grid Engine cell).

Diagnostics flag CPU or RAM at 95%, swap at 80%, load per processor at 1 and queue occupancy at 100% or higher. Job CPU efficiency below 25% is flagged for runs of at least one minute. Only measurements fully inside the run count towards these checks. Thresholds are heuristics. Other jobs can contribute to node load.

The interface supports English, Russian, Serbian, Hindi, Spanish, and Simplified Chinese, with light and dark themes and a mobile layout.

**Overview** shows node availability, CPU usage weighted by logical processor count, RAM usage and queue slot occupancy across the whole cluster. Filters on Nodes and Queues do not affect these totals. Open a resource card for its history. Arrows compare successive snapshots. The view refreshes about once a minute while visible and marks stale or partial data.

**My jobs** shows your current job counts by status. Select a status to open the corresponding jobs. **Completed today** opens the history for the calendar day in your profile time zone. These shortcuts replace filters on the destination view. The daily count refreshes about every five minutes and at midnight. A notice indicates when only a limited accounting window is available.

The **Cluster load** chart compares CPU, RAM and queue slot usage over the last 24 hours. Select 1, 6 or 24 hours, 7 or 30 days. Click legend labels to hide lines, toggle event markers or drag to zoom. Gaps mean no measurements were available. The chart refreshes about every five minutes while visible unless zoomed in.

**Queue utilization** ranks queues by occupied slots divided by total slots. Expand the top five to see all queues. Stripes indicate reservations. Arrows compare utilization with the previous snapshot. Select a queue name for details or its bar for slot history. The status icon summarizes queue instances on hosts.

**Active problems** checks current node and queue states, load average against logical processor count, and CPU, RAM and swap against your red threshold. It also checks stale snapshots and unresolved collection or import failures. Click a problem to open the incident or the affected resource. **Recent events** shows five grouped entries. The overview and Events share the same feed of up to 500 records, refreshed every 30 seconds while visible.

In **Profile → Overview and menu**, select one or more overview blocks and up to four primary mobile tabs. By default the bottom bar shows Overview, Jobs, Queues, Nodes and **More**. All remaining tabs, settings, the API reference and the changelog are available under **More**. Select **Restore defaults** and then **Apply** to reset both lists. Desktop navigation stays unchanged.

Open **Profile → Permissions** to see which actions are available in this cluster. A check mark means allowed, a cross means denied and a clock marks a planned feature.

[Architecture and deployment options](docs/en/architecture.md) · [Single server](docs/architecture/01-single.svg) · [Local history](docs/architecture/02-local-history.svg) · [Two replicas](docs/architecture/03-ha-pairs.svg) · [Independent scaling](docs/architecture/04-scale.svg) · [Remote agent](docs/architecture/05-agent.svg)

[Infrastructure requirements for high workloads](docs/en/infrastructure.md)

[Prometheus monitoring](docs/en/monitoring.md) · [Мониторинг Prometheus](docs/ru/monitoring.md)

## Screenshots

The screenshots show fictional workloads on a sample Grid Engine cluster with 1,502 hosts (`cn1000`–`cn2000` and `gn1000`–`gn1500`).

The **Overview** view brings together cluster load, your jobs, queue utilization, active problems and recent events.

![Overview with resource trends, job totals, queue usage and incidents](docs/screenshots/overview.png)

The **Jobs** view puts clickable status counts beside the active job table. Each row shows the job's queue, compute node, slot count, and elapsed run time when available. Both **My jobs** and **All jobs** show 20 rows per page by default. Choose 10, 20 or 50 rows, use the arrows or enter a page number. Filters and status counts cover the full list. Automatic refresh keeps the current page when available. Active jobs and history initially show the largest job ID first. Click a column heading to sort, then click again to reverse the order. On mobile, choose the field above the list and use the arrow to change direction. Reset filters restores descending ID order.

![Desktop Jobs view with status counts, queue and node filters, and a table of active jobs](docs/screenshots/active-jobs.png)

<details>
<summary>Queue, node, and event previews</summary>

The **Queues** view shows aggregate slot usage and the total number of active jobs beside per-queue slot, CPU, and memory usage.

![Desktop Queues view with a slot usage chart and five queue cards](docs/screenshots/queues.png)

The **Nodes** view pairs cluster-wide CPU and memory charts with host cards that show availability, resource utilization, and slot usage. The desktop screenshot shows the first 12 cards, sorted by logical processor count.

![Desktop Nodes view with availability counts, CPU and RAM charts, and a grid of compute host cards](docs/screenshots/nodes.png)

The **Events** view groups cluster changes by date. The calendar and filters narrow the feed, and event links open the corresponding node or queue card.

![Desktop Events view with a date range calendar, two days of events, and an expanded slot change](docs/screenshots/events.png)

</details>

Explore the expanded [node details](docs/screenshots/node-details.png) and [queue details](docs/screenshots/queue-details.png) with sample resource values and host-specific limits.

| View | Desktop light | Desktop dark | Mobile light | Mobile dark |
| --- | --- | --- | --- | --- |
| Overview | [PNG](docs/screenshots/overview.png) | [PNG](docs/screenshots/overview-dark.png) | [PNG](docs/screenshots/overview-mobile.png) | [PNG](docs/screenshots/overview-mobile-dark.png) |
| Jobs | [PNG](docs/screenshots/active-jobs.png) | [PNG](docs/screenshots/active-jobs-dark.png) | [PNG](docs/screenshots/active-jobs-mobile.png) | [PNG](docs/screenshots/active-jobs-mobile-dark.png) |
| Queues | [PNG](docs/screenshots/queues.png) | [PNG](docs/screenshots/queues-dark.png) | [PNG](docs/screenshots/queues-mobile.png) | [PNG](docs/screenshots/queues-mobile-dark.png) |
| Nodes | [PNG](docs/screenshots/nodes.png) | [PNG](docs/screenshots/nodes-dark.png) | [PNG](docs/screenshots/nodes-mobile.png) | [PNG](docs/screenshots/nodes-mobile-dark.png) |
| Events | [PNG](docs/screenshots/events.png) | [PNG](docs/screenshots/events-dark.png) | [PNG](docs/screenshots/events-mobile.png) | [PNG](docs/screenshots/events-mobile-dark.png) |

## Prerequisites

- Make builds require GNU Make and Go 1.26.12 or later.
- Nix builds require the `nix-command` and `flakes` features. The `flake.lock` file pins Nixpkgs. Nix fetches Go and the module dependencies.

## Build and run

To build with Make, run the following command from the project root.

```sh
make
```

The binaries are written to `bin/`. Use `make backend`, `make agent` or `make frontend` to build one component. If Go is outside your `PATH`, pass its path, for example `make GO=/usr/local/go/bin/go`.

Run `make check-go` to check the active compiler and `make govulncheck` to scan the project. Builds with `VERSION` run both checks automatically and stop if either fails. Unversioned builds only check the compiler. The scanner runs via `go run` and needs access to the Go vulnerability database. To use an installed scanner, pass `GOVULNCHECK=/path/to/govulncheck`.

To build versioned release binaries, run `make VERSION=v1.0.0`. It writes `bin/ageui-backend-v1.0.0`, `bin/ageui-agent-v1.0.0` and `bin/ageui-frontend-v1.0.0`. All three report the embedded version with `--version`.

To build with Nix, run the following command.

```sh
nix --extra-experimental-features 'nix-command flakes' build path:.
```

The binaries are available in `result/bin/`. If your Nix configuration already enables `nix-command` and `flakes`, run `nix build path:.`. The `path:.` form also works before newly added flake files are tracked by Git.

If the backend runs outside a trusted host, configure the [Grid Engine agent](docs/en/agent.md). The following example uses local mode.

In the first terminal, configure authentication and `SGE_ROOT`, then start the backend. [Startup configuration](docs/en/configuration.md)

```sh
BIN_DIR=./bin
# After building with Nix, use BIN_DIR=./result/bin
"$BIN_DIR/ageui-backend"
```

In a second terminal, start the frontend.

```sh
BIN_DIR=./bin
# After building with Nix, use BIN_DIR=./result/bin
"$BIN_DIR/ageui-frontend"
```

Open <http://127.0.0.1:8000>. By default, the frontend serves static pages and proxies `/api/` requests to the backend at `127.0.0.1:8001`.

The frontend can also serve the web UI directly over HTTPS on port 443. [Direct HTTPS configuration](docs/en/configuration.md#direct-access-by-https)

Sessions last 24 hours from sign-in by default. Set `AGEUI_SESSION_TTL=8h` or pass `--session-ttl=8h` to the backend to change the lifetime. The expiration time stays fixed while you browse or refresh jobs. Sessions live in process memory by default. [High availability](docs/en/configuration.md#multiple-replicas) shares sessions and cluster snapshots through PostgreSQL and elects one backend to run background workers.

The backend can optionally store minute-by-minute queue and node metrics in SQLite or PostgreSQL. [Metrics storage configuration](docs/en/configuration.md#metrics-storage)

## Tests

From the repository root, run the Go tests, `go vet`, integration, PostgreSQL HA and Chromium checks with [Docker Compose](tests/docker-compose.yml).

```sh
docker compose -f tests/docker-compose.yml run --build --rm tests
```

The [image](tests/Dockerfile) includes the current sources. The build downloads dependencies. The test container runs offline and creates a disposable PostgreSQL cluster. Append `make test-ui` to run only the browser tests.

Run `make test-gridengine` separately to start the [Grid Engine profile](tests/gridengine/test.sh) in Docker. It creates a private Grid Engine 8.1.9 cluster with one master and two execution hosts. The test submits one held job per host, releases both through the agent over mTLS and checks how AgeUI parses the queue, host, slot count and exit status from live `qstat` snapshots and `accounting` records. Compose removes the containers and network after the run. The test does not connect to your cluster or start the AgeUI web services.

[Security checks](.github/workflows/security.yml) run on pull requests, pushes to `main`, every Monday at 04:17 UTC and on manual dispatch.

[GitLab CI](.gitlab-ci.yml) runs the same checks for merge requests, pushes to the default branch, manual pipelines and scheduled pipelines. Use a runner with Docker or Kubernetes support and access to Go modules and the vulnerability database. To match the GitHub schedule, [create a GitLab pipeline schedule](https://docs.gitlab.com/ci/pipelines/schedules/) on the default branch with cron `17 4 * * 1` and timezone UTC.

Run `make security-test` for `go vet`, unit tests with the race detector and integration tests. These cover HTTP headers, cookies, session revocation, Origin checks and security logging. The race detector requires CGO and a C compiler. Run `make govulncheck` separately to check the current vulnerability database.

```sh
go test ./...
go test -tags=integration ./tests
```

The first command runs unit tests. The second builds and starts both services with a test LDAP server and Grid Engine fixtures in a temporary directory. Integration tests need access to local TCP sockets and use fixtures in place of live LDAP and Grid Engine services.

Set `AGEUI_TEST_POSTGRES_DSN` to a disposable PostgreSQL test database to run the PostgreSQL storage test. The test creates the metrics schema and removes its own samples.

Set `AGEUI_TEST_HA_DSN` to a **disposable PostgreSQL 14+ database** to include HA tests. The integration test creates and drops its own schema, kills a test backend and terminates the dedicated test election connection. Both CI pipelines use an ephemeral PostgreSQL 16 service.

The optional browser suite runs the frontend JavaScript in headless Chrome or Chromium against local API fixtures. It needs local TCP sockets.

```sh
AGEUI_TEST_CHROME=/path/to/chromium go test -tags=browser ./frontend
```

## Logs

The frontend and backend write newline-delimited JSON logs to stdout. The `component` field identifies the process. HTTP request logs include the method, path, status, response size in bytes, and duration in milliseconds. Responses with status 5xx are logged at `ERROR`. Copy the `X-Request-ID` response header to find the same request in frontend and backend logs. The backend logs sign-in outcomes, and the frontend logs API proxy failures. Backend request logs include `username` for a valid session or a successful sign-in. The value comes from the session or verified LDAP or OIDC identity. Logs omit passwords, request bodies, cookies, and URL query strings.

Set `AGEUI_LOG_LEVEL=DEBUG` or pass `--log-level=DEBUG` to see successful Grid Engine refreshes and their timings in the backend log. The default level is `INFO`.

When sign-in returns `directory_unavailable`, the `ldap_login` event includes the `stage` and `reason` fields. If LDAP returns a result code, the event also includes `ldap_result_code`.

## Documentation

| Language | Overview | Structure | API | Configuration |
| --- | --- | --- | --- | --- |
| English | [README](README.md) | [Project structure](docs/en/structure.md) | [API reference](docs/en/api.md) | [Startup configuration](docs/en/configuration.md) |
| Русский | [Обзор и запуск](docs/ru/README.md) | [Структура проекта](docs/ru/structure.md) | [API](docs/ru/api.md) | [Настройки запуска](docs/ru/configuration.md) |

[Project roadmap (Russian)](TODO.md)
