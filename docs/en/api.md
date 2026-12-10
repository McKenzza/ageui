# API

For troubleshooting, use the `X-Request-ID` response header to find the corresponding `request_id` in the logs. The frontend generates the ID and passes it to the backend.

- `POST /api/login` accepts `username` and `password` as `application/x-www-form-urlencoded` fields. On success it returns `204` and sets a session cookie.
- `POST /api/logout` ends the session, clears the cookie, and returns `204`.
- `GET /api/jobs` returns a JSON array containing only jobs whose Grid Engine owner matches the LDAP username in the session. An empty list is returned as `[]`. If a snapshot refresh fails, the response contains the last available list and the `X-AgeUI-Jobs-Stale: true` header. Requests without a valid session receive `401`. `started_at` contains the job start time in Unix seconds when Grid Engine reports it.
- `POST /api/jobs/refresh` requests a fresh snapshot and returns jobs in the same format as `GET /api/jobs`. Concurrent requests share one `qstat` invocation.
- `GET /api/jobs/<id>` returns an array of `{name, value}` fields from `qstat -j` for one job. The job must belong to the session user both in the shared snapshot and in the live result. Optional fields appear when Grid Engine reports them, including job accounting attributes, parallel environment, dependency IDs and submission attributes. The endpoint returns `404` if the job is outside the user’s snapshot or the live record cannot be verified, and `502` if the query fails.
- `GET /api/jobs/history` reads recent completed records from the active `$SGE_ROOT/$SGE_CELL/common/accounting`. The first request shows jobs completed in the past month from at most the last 1 GiB of the file. Older data is loaded on demand in 32 MiB blocks by default. Once the block has no more pages, use `older=1` with `cursor` set to `page_cursor`. The current page is filled up to its limit, and `next_cursor` is returned if the expanded snapshot contains another page. Repeated records of the same job are skipped across blocks. List and detail requests share that index. The first request or a file rotation builds it from the window. Appends update it from the last complete record while old offsets are dropped as the window advances. The index provides the page count. Filters by name, queue, node, or result also read candidate records. Change the block size with the backend flag `--accounting-tail-bytes` (4–512 MiB). Timestamps in responses are Unix seconds. Each job shows its latest record and its `task_number` (0 for a non-array job, or `null` if absent). The codes apply to that record. The response has `jobs`, `page_cursor` to revisit the current page, `snapshot_cursor` for the first page of the same snapshot, optional `next_cursor`, `total_pages` for the loaded and filtered snapshot, and `truncated`. Query parameters are `limit` (10, 20 by default, or 50) and `cursor`. Page requests exclude records appended after the snapshot. A request without a cursor starts a new snapshot. If the snapshot falls outside the current window or the file changes generation, the API returns `409`. Restart from the first page without a cursor. Search covers the active file. `runtime_seconds` contains the latest record's duration in seconds, or `null` if unavailable.
  History filters apply to the latest job records across the snapshot before pagination. `q` matches an exact numeric ID or a name substring. `queue` and `node` match substrings case-insensitively. `ended_from` is inclusive and `ended_before` exclusive, both in Unix seconds. `result=error` matches nonzero `failed` or `exit_status`, and `result=success` matches two zero codes. `block_bytes` reports the block size in bytes. The browser requests up to four blocks sequentially per click, typically up to 128 MiB. When changing filters, pass the latest expanded `snapshot_cursor` to return to the first page while retaining the loaded blocks.
- `GET /api/jobs/history/<id>?submission_time=<unix_seconds>` returns `{name, value}` fields from the latest matching accounting record for the session user, within the same bounded window. The fields include `cwd`, `submit_host`, and `submit_cmd` when accounting records them. The submission time from the history list distinguishes reused job IDs. Use `records=1` for a `{fields, records}` response. The execution records are ordered newest first and include `task_number`, the record number within that task in the available window, start and end times, `runtime_seconds`, `failed`, and `exit_status`. The API does not infer a job-wide outcome from partial accounting data. Pass `cursor` to keep details within the list snapshot. A missing or inaccessible record returns `404`. An expired snapshot returns `409`.
- `GET /api/queues` returns the cluster queue names read from Grid Engine files for a valid session. It returns `[]` if those files are unavailable.
- `GET /api/queues/usage` returns cluster queue slot counts from a shared snapshot of `qstat -g c`, refreshed once per minute. Each entry has `name` and `slots` with `used_slots` and `total_slots`. Configured queues without counters have `slots: null`. When supplied by Grid Engine, `slots.available_slots` and `slots.reserved_slots` report the scheduler’s `AVAIL` and `RES` counts. `updated_at` records the time of the successful slot snapshot. The last successful slot counts are served with `stale: true` after a failed refresh. The `jobs` object contains the number of unique active job IDs assigned to the queue and their average allocated slots. Allocations from multiple tasks of one array job are summed within the queue. Pending jobs, jobs without slot allocations, and unassigned jobs are excluded. The average is `null` for an empty queue, and `jobs` is `null` when the shared jobs snapshot is unavailable or stale. The optional `memory` field aggregates host-wide `MEMUSE` and `MEMTOT` from the shared `qhost` snapshot. Each host is counted once per queue. Both sums cover only hosts reporting both metrics. `reported_hosts`, `total_hosts` and `stale` describe the snapshot. The optional `cpu` field uses the same host snapshot. `total_processors` is the sum of logical processors across hosts that report CPU usage and a processor count. `used_processors` is the sum of each host’s logical processor count multiplied by its CPU utilization as a fraction. The field includes `reported_hosts`, `total_hosts` and `stale`. Add `summary=1` to receive an object with the array in `queues` and an overall `memory` snapshot. The overall RAM counts each execution host attached to at least one queue once, even if it belongs to multiple queues.
- `GET /api/queues/hosts?queue=<name>` returns configured execution hosts from the shared classic qmaster spool snapshot. `hosts` lists individual hostnames after expanding host groups. `parameters` contains configured job submission and limit fields when present, preserving any host and group overrides. `complete` is false when a group could not be resolved. `stale` is true if the last read failed. A `404` means the queue has no readable host configuration. The queue card then uses the node status snapshot.
- `GET /api/nodes` returns the configured execution hostnames from the classic qmaster spool directory `exec_hosts` for a valid session. The list is loaded at backend startup and excludes the special `global` entry. If the spool directory cannot be read, the endpoint returns `503`.
- `GET /api/nodes/status` returns an authenticated node snapshot with `nodes`, `updated_at` and `stale`. The backend runs `qhost -xml -q -F` with a selected resource list once per minute. The optional `complexes` object contains additional reported topology, load, RAM and swap values. Host cards report architecture, processors, load average, CPU utilization, RAM, scheduler memory and queue instance state and slot counts when supplied. Until the first successful sample, the response uses configured node names and a null timestamp. After a refresh failure, the last successful sample is marked stale.

API errors return JSON with a stable `code` and a Russian `error` message. For POST requests, the `Origin` header must match `AGEUI_ORIGIN`.

The active jobs list and refresh responses include `X-AgeUI-Username` (the percent-encoded signed-in username) and `X-AgeUI-Build` (the backend build identifier). Once a snapshot has been fetched, those responses also include `X-AgeUI-Jobs-Updated-At`, the UTC RFC 3339 timestamp of the last successful snapshot. It remains unchanged when a refresh fails.

Job ownership comes only from the server-side session established after LDAP password verification. Request parameters, bodies, and username headers cannot select another owner. The backend runs `qstat` as its own system account and filters the shared snapshot before returning it.

Each job has a cluster queue name in `queue` and an execution host in `node`, parsed from its `queue@host` instance. When Grid Engine has not assigned or reported a host, `node` is `null`.

## Additional node resources

The node status response includes optional `extra_resources` when `--node-extra-complexes` or `AGEUI_NODE_EXTRA_COMPLEXES` is set. Each entry is keyed by the configured resource name and contains `value` and an optional `scope` code from `qhost`. The expanded node card shows these values under **Additional resources**.

## Metrics history

`GET /api/metrics/history?kind=queue&name=sandbox` requires a valid session. Set `kind` to `queue` or `node` and use the exact queue name or execution hostname from the live API, including its domain if present. The backend uses its configured cluster ID.

Optional `from` (inclusive) and `to` (exclusive) are UTC Unix seconds. By default the endpoint returns the 24 hours ending at the current time. Use consecutive ranges of up to 31 days each for longer periods.

```json
{
  "cluster_id": "production-ge",
  "kind": "queue",
  "name": "sandbox",
  "samples": [
    { "sampled_at": 1796806800, "data": { "used_slots": 12, "total_slots": 48 } }
  ]
}
```

- Queues report `used_slots`, `total_slots`, and, when available, `available_slots`, `reserved_slots`, `jobs`, `memory` and `cpu`. The latter two include the counts of reporting and total hosts, as in the live API.
- Nodes report `queues` with instance state and slot counts and, when available, `processors`, `load`, `cpu_percent`, `memory_used_bytes`, `memory_total_bytes` and `m_mem_free_bytes`.
- Samples are ordered by UTC timestamp. The latest 24 hours have minute samples. Older intervals have five-minute rollups with `resolution_seconds: 300`, `samples` (number of observations) and `peak_percent` by utilization view when available. Numeric fields in `data` are averages and states are last reported values. A range without data returns `samples: []`.
- Invalid parameters return `400 invalid_metrics_query`. Disabled storage returns `503 metrics_disabled`, and a database failure returns `503 metrics_unavailable`.

### Queue slot utilization

`GET /api/metrics/history?kind=queue&view=queue_slots&name=sandbox&name=compute.q` returns the combined series opened from the queue utilization ring. Repeat `name` for each queue to include. The ring and history chart use the same search and queue selection. The default window is the last 24 hours. An explicit `from` and `to` can cover up to 90 days, subject to the configured retention period.

The response contains `step_seconds` and up to 360 ordered `points`. Each point contains `at` (the start of the interval in Unix seconds), `used_slots`, `total_slots`, and `samples` (the number of minutes with measurements). The API sums the slot counts of the reporting queues for each minute, then averages those sums over the interval. The chart divides the mean used slots by the mean total and displays the result on a 0–100% scale. Intervals without measurements or with zero total capacity appear as gaps.

### Node CPU and RAM utilization

`GET /api/metrics/history?kind=node&view=node_cpu&name=node01.example.org` returns the CPU history. Use `view=node_ram` for RAM and repeat `name` for each included node. Each ring opens its own metric using the nodes that match the filters. Like the queue chart, the default window is 24 hours, with up to 90 days available where retained and at most 360 points.

Points contain `at`, `used`, `total`, and `samples`. CPU uses logical processors and weights usage by processor count. RAM uses bytes. Each minute sums reporting nodes, and each point averages those sums over its interval. The utilization views also accept `POST /api/metrics/history` with the same fields in an `application/x-www-form-urlencoded` body and a matching `Origin` header. This accommodates selections with many hostnames.

The queue, CPU and RAM charts also support `mode=separate`. It returns `step_seconds` and `series`, an array of objects with `name` and `points`. The point fields are `at`, `used`, `total`, and `samples` for all three charts. Each series averages the data for one selected queue or node. Requests accept up to 12 names in this mode and return at most 2,400 points across all series. The interface lets users page through longer selections.

Charts merge minute samples and rollups, weighting intervals by their successful measurements. Windows that include older data use five-minute boundaries or a larger multiple of five minutes. A partial interval at the edge uses the stored full rollup. For a single object or a separate series, aggregated points include `peak_percent` when available.

### Job CPU binding

The active job card opens the topology automatically when the authenticated job details include a granted `binding` or `exec_binding_list`. It fetches `GET /api/nodes/topology?name=<hostname>` for the job's execution host when it can identify it in the assignment list, then fetches other hosts as selected. The endpoint accepts a full hostname or an unambiguous short name. It returns `cpu` and optional `numa` and `in_use` strings from the shared `qhost` snapshot. The job card highlights that job's reported binding and keeps the reported coordinates when they cannot be matched. The node card uses `in_use` to highlight all cores and threads with a binding on the host.
