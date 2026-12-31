# Grid Engine agent

[Documentation](README.md) · [На русском](../ru/agent.md)

Use the optional agent when the backend runs outside the set of trusted Grid Engine hosts, for example in Kubernetes. One agent serves one cluster and cell. The frontend and browser only communicate with the existing AgeUI API. No Kubernetes resources are required to run the agent.

## Prepare the trusted host

Build with `make agent` and copy `bin/ageui-agent` to an existing Grid Engine client host. Run it as a dedicated unprivileged OS user with the required submit host permissions, Grid Engine environment and read access to accounting. Administrative commands also require the corresponding host and user privileges. Keep the installation, client binaries and agent configuration outside the service user's write access. The agent runs the clients under its own OS identity.

Use separate certificates for the agent and backend. Issue a server certificate for the DNS name in the agent URL and a client certificate with client authentication usage and the exact DNS SAN in `--client-name`. Use a dedicated client CA, restrict private key permissions and allow inbound connections only from backends. Restart the processes after replacing certificates. Both peers require TLS 1.3.

## Issue and renew certificates

The [script](../../scripts/agent-certs.py) requires Python 3 and `cryptography` 40 or later. Use it for a dedicated AgeUI CA. Run the commands from the repository root and keep the output in a private location outside the repository.

```sh
scripts/agent-certs.py init "$HOME/ageui-certs" --host agent.example.org --client-name backend.example.org
scripts/agent-certs.py check "$HOME/ageui-certs"
scripts/agent-certs.py renew "$HOME/ageui-certs" "$HOME/ageui-next" --days 90
```

Without `--host`, the agent SANs are `localhost` and `127.0.0.1`. Repeat `--host` for several addresses. The default `--client-name` is `ageui-backend`. Leaf validity defaults to 90 days (`--days`), new CA validity to 365 days (`--ca-days`).

The `renew` command preserves SANs and unencrypted RSA keys of at least 2048 bits, verifies signatures and writes to a new directory. Add `--renew-ca` to renew the CA or repair duplicate Basic Constraints. In that case update the trusted CA on both sides. No CSRs are required.

Keep the full set and `ca.key` on a protected issuance machine. Give the agent only `ca.crt`, `agent.crt`, `agent.key` and the backend only `ca.crt`, `backend.crt`, `backend.key`. Adjust the paths below accordingly. Both agent `--ca` and backend `AGEUI_AGENT_CA` use copies of the same `ca.crt`. Restart both processes after deployment.

## Start the agent

```sh
bin/ageui-agent --listen 10.0.0.5:9443 \
  --sge-root /opt/gridengine --sge-cell default --cluster-id research \
  --ca /etc/ageui/backend-ca.pem --client-name backend.example.org \
  --cert /etc/ageui/agent.pem --key /etc/ageui/agent.key
```

The example assumes that `agent.example.org` resolves to the agent address. The default listener is `127.0.0.1:9443`. The installation and cell default to `SGE_ROOT` and `SGE_CELL`, with `default` as the cell fallback. The cluster ID defaults to the cell.

## Configure the backend

Keep existing authentication, database and public URL settings. Add the following settings on every API replica.

```sh
export AGEUI_GRIDENGINE_MODE=remote
export AGEUI_AGENT_URL=https://agent.example.org:9443
export AGEUI_AGENT_CA=/etc/ageui/agent-ca.pem
export AGEUI_AGENT_CERT=/etc/ageui/backend.pem
export AGEUI_AGENT_KEY=/etc/ageui/backend.key
export AGEUI_METRICS_CLUSTER_ID=research
export SGE_CELL=default
bin/ageui-backend
```

The backend needs no Grid Engine binaries or shared filesystem. It contacts the agent at startup and checks cluster and cell on every request. It uses the installation path reported by the agent for history and notification checkpoints. If you also set `SGE_ROOT` on the backend, it must match. Preserve the existing source path and cluster ID when migrating. In HA, configure the same agent order on every replica. If the agent is unavailable, the backend never runs commands locally. To return to local mode, restore local access, unset the agent connection settings, set `AGEUI_GRIDENGINE_MODE=local` and restart.

## Agent failover

Set `AGEUI_AGENT_URLS` or `--agent-urls` on the backend instead of `AGEUI_AGENT_URL`. Setting both is invalid. This example configures two addresses for one cell.

```sh
unset AGEUI_AGENT_URL
export AGEUI_AGENT_URLS=https://primary.example.org:9443,https://backup.example.org:9443
```

Upgrade all agents first. Give each a distinct ID and a certificate covering its DNS name. Use the same trust chain, cluster, cell, `SGE_ROOT` path, extra complexes, `--allow-writes` grants and readable accounting file. For automatic promotion use [coordinated collection](#coordinated-collection). With fixed roles only the first agent may be `active`. Set the others to `standby` or `passive`. On failover the backend issues direct requests and never enables another collector. Keep the single origin setting for older agents.

Each replica selects the first ready address in order. At cold start the first available agent establishes the operation set and accounting boundary. These are trusted inputs, so verify all endpoints before deployment. The backend checks mTLS, protocol v1, process identity, cluster, cell and qmaster readiness. Switching requires the same installation path, matching grants and matching bytes up to 4096 bytes before the last verified file boundary. A lagging agent must catch up. This check cannot prove the entire file is identical. Open ranges stay bound to the original agent. The importer revalidates the stored checkpoint.

Replicas probe every 30 seconds. On a read failure the backend can check alternatives in parallel and retry the read once. Selection takes up to 4 seconds within a 10-second request budget. A switch starts a 5-second cooldown. With fixed roles the next periodic check restores a recovered primary. If all agents are unavailable, cached data remains visible with stale warnings. Look for `grid_engine_agent_selected` in backend logs.

Mutations are never retried automatically. If acknowledgement is lost, the outcome remains unknown. The backend requests current state. Verify the job, queue or role in Grid Engine before submitting another change.

## Permissions and limits

By default the agent reads jobs, nodes, queues, roles, spool metadata and accounting. All clients with the configured identity can read cluster-wide data. Protect the backend certificate as a service credential. The backend enforces session permissions, ownership, confirmations and user audit. The agent authenticates the backend, validates operation parameters and enforces service-wide grants. It does not authenticate individual browser users.

Opening **Grid Engine quotas** in a user card requests the optional read-only operation `quotas`. It runs `qquota -xml -u LOGIN` for one login with a 2 MiB output limit. Install the client alongside `qstat` and update the agent to enable this view. Older agents and installations without the client remain eligible for failover. A quota request failure alone does not trigger failover.

To permit changes, add only the required categories to the agent's `--allow-writes` flag and restart. For example, `--allow-writes=jobs,queues` permits both groups. AgeUI permissions and Grid Engine permissions still apply.

- `jobs` covers personal and administrative job actions, including deletion and priority changes.
- `queues` covers queue state, slots, membership, access lists and thresholds.
- `roles` covers changes to Grid Engine operators and managers.

For example, use `--allow-writes=queues --allow-actions=queue-state:-d --allow-queues=compute.q` to allow only disabling instances of compute.q. Omitting `--allow-actions` retains all actions in the granted categories. A comma-separated list restricts all categories together. Unknown actions and actions outside the granted categories prevent startup.

- `jobs` — `hold:u`, `hold:o`, `release:u`, `release:o`, `cancel`, `cancel-tasks`, `set-priority`, `job-state:-sj`, `job-state:-usj`, `job-state:-rj`.
- `queues` — `queue-state:-cq`, `queue-state:-sq`, `queue-state:-usq`, `queue-state:-e`, `queue-state:-d`, `queue-setting:slots`, `queue-setting:instance-slots`, `queue-setting:seq_no`, `queue-setting:priority`, `queue-host:-aattr`, `queue-host:-dattr`, `queue-list:user_lists`, `queue-list:xuser_lists`, `queue-list:load_thresholds`.
- `roles` — `role:-am`, `role:-dm`, `role:-ao`, `role:-do`.

Use exact comma-separated queue names in `--allow-queues`, without wildcards or host suffixes. Every target must match. This restriction blocks changes to jobs without an assigned queue. Roles and reads are unaffected. Configure identical grants across all addresses of a cluster.

Before executing a command the agent rechecks job owner, number, submission time and state, queue configuration, instance state and slots, or role membership as applicable. It denies unverifiable changes. External clients can still change cluster state between verification and execution.

Synchronize clocks and upgrade agents and backends in one maintenance window. Mixed versions retain reads but reject writes. Each request expires after 30 seconds, is bound to an agent run and cannot be replayed. Check cluster state before retrying after a lost response. Locate `operation_id` in both logs. For user audit, match backend `audit_request_id` with agent and audit record `request_id`.

The private protocol accepts named operations. It does not accept a shell command or caller-selected file path. The agent admits eight concurrent requests. Commands have a 10-second deadline and a 32 MiB output limit. Accounting reads transfer up to 1 MiB per range and reject a changed file generation. Check the actual cluster state after a failed write before trying again.

Run `make test-integration` for the frontend, backend and agent with synthetic data. Run `make test-gridengine` for real jobs and accounting on the disposable two-node Docker cluster. See [Compose and kind deployment tests](deployment-tests.md) for network isolation, upgrades and rollback.

## Agent diagnostics

Set a unique, stable ID with `--agent-id` or `AGEUI_AGENT_ID` on the agent. The flag takes precedence. The default is the hostname. Use 1–128 ASCII letters, digits, underscores, dots or hyphens, starting with a letter, digit or underscore. Set an explicit ID if hostnames change or several agents share a host. Each start generates a fresh `run_id`.

Use the agent port and a client certificate accepted by `--client-name`. Both checks require the configured cluster and cell. For a process-only check, replace `health` with `live`.

```sh
curl --cacert /etc/ageui/ca.crt --cert /etc/ageui/backend.crt --key /etc/ageui/backend.key \
  -H 'Content-Type: application/json' -H 'AgeUI-Agent-Protocol: 1' \
  -d '{"Cluster":"research","Cell":"default"}' https://agent.example.org:9443/v1/health
```

- `POST /v1/live` returns `{"alive":true}` even when all command slots are busy. It does not run Grid Engine clients.
- `POST /v1/health` returns HTTP 200 for a completed check. Inspect `ready` before routing traffic. Check `qmaster` separately. The read-only `qconf -sm` probe has 1.5 seconds. The whole check has 3 seconds. A concurrent check or full pool returns 503, a probe deadline returns 504.
- `clients` checks executables needed by the enabled operations. `configuration` checks that the cell's `common/bootstrap` is readable and nonempty. `accounting` is `readable` (including empty), `absent` or `unavailable`. Only the last blocks readiness. Missing clients, configuration failures, invalid certificates or an unreachable qmaster also block readiness.
- `server_expires` and `client_expires` are UTC expiry times of the active leaf certificates. `expiring_soon` warns within 30 days. `client_version` uses the first version line of `qstat -help` or an empty string if unknown. `operations` lists permitted operations after service grants. `limits` reports concurrency, byte limits and deadlines in seconds.

The v1 request and response header `AgeUI-Agent-Protocol` may be absent on older peers. An explicit mismatch is rejected (426 on the agent). The backend checks responses starting with `root`. Different application builds can use v1 together. An old agent may return 403 for diagnostics. Keep the existing backend checks during rollout. To avoid a service gap, start a replacement agent in parallel with a separate ID and address, verify readiness, then switch HA backends one at a time. Drain the old endpoint before stopping it. A single process restart can interrupt service. Never retry a write automatically.

## Agents in Administration

Open **Administration → Agents** with `admin.system.read`. This read-only tab shows an empty list in local mode and refreshes every 15 seconds. For one address the backend caches the probe for 15 seconds. For multiple addresses it displays results from background checks (every 30 seconds) and failover. Refreshing the page does not change the selection.

Addresses appear in priority order. Agent mode and the current backend replica’s selection appear separately. Check the last switch reason, qmaster connectivity, accounting and certificate expiry. Expand a card for versions, uptime, allowed operations and snapshot freshness. Older agents may omit the new `POST /v1/health` fields `uptime_seconds`, `sources` and `errors`. Only operation names and timestamps are retained for the last five distinct failed operations. When buffering is enabled the card shows space used and records lost since agent startup.

## Prometheus

Enable `--prometheus-enable` for a separate, unauthenticated HTTP listener at `127.0.0.1:9093/metrics`. Restrict it to the monitoring network. See [agent metrics and background checks](monitoring.md#grid-engine-agents).

## Background collection

Set `--collector-mode` or `AGEUI_COLLECTOR_MODE` on the agent and restart. Flags override environment variables. Use `passive` (default) for existing on-demand operation. A `standby` agent also checks readiness every 30 seconds, even with Prometheus disabled. Both modes accept direct requests and keep no snapshots. A fixed `active` agent starts all seven collectors. Assign one active agent per cluster and cell. For automatic election use `coordinated`. Stop the old collector before enabling a replacement.

At startup the backend detects snapshot version 1 on an active agent. Restart the backend after switching modes or upgrading the agent. With older agents, passive mode or standby it keeps using direct mTLS requests. A failed snapshot read keeps the last data marked stale. Remote mode never runs commands locally. Keep both clocks synchronized and configure the same extra complexes on both services.

The HA leader reads jobs, nodes, usage, queues and groups. Each replica reads roles independently and treats stale roles as unknown. The agent uses the resource catalog when collecting nodes. Manual job refreshes, mutation authorization and target checks still query Grid Engine directly. The backend checks for changes every 5–30 seconds. Metrics use the agent’s collection time in whole seconds. A repeated read does not generate another sample, including after a leader change. Only the latest publication is available. Polls can skip intermediate samples during outages.

The cache lives in memory. Restarting clears it and changes the run ID. Inspect `collector_mode`, `interval_seconds` and `operations` in the health response.

| Source | Default | Snapshot contents |
| --- | --- | --- |
| `jobs` | 30s | Jobs by owner with hold types, active job count and per-queue job counts and mean slots |
| `nodes` | 60s | Hosts, topology, CPU, memory, selected resources and number of hosts reporting each extra resource |
| `usage` | 60s | Queue slots and total used and configured slots |
| `roles` | 60s | Explicit managers and operators for display |
| `queues` | 300s | Queue settings in source order |
| `groups` | 300s | Resolved hosts by group |
| `resources` | 300s | Complex catalog and resource names for qhost |

Set `--collect-<source>-interval` or `AGEUI_COLLECT_<SOURCE>_INTERVAL` using a duration from `5s` to `24h`, for example `--collect-jobs-interval=45s` or `AGEUI_COLLECT_NODES_INTERVAL=2m`. Configure additional resources with `--node-extra-complexes=gpu,license_eda` or `AGEUI_NODE_EXTRA_COMPLEXES`. The first node poll waits for resource discovery. Each interval starts when the previous attempt finishes.

At most two collectors run concurrently within the eight agent slots. Each attempt has 10 seconds for all commands and parsing. Snapshot responses are limited to approximately 32 MiB. Listing queues or groups takes one command plus one per entry. Held jobs require two extra commands. In one two-node Grid Engine 8.1.9 Docker run with one queue, no groups and two held jobs, the initial seven polls used 11 client invocations excluding probes. Each source took 7–24 ms. Measure your own load with `ageui_agent_command_duration_seconds_count` and the duration histogram.

Use the same mTLS credentials as for diagnostics. Send `{"Cluster":"research","Cell":"default","Args":["jobs"]}` to `POST /v1/snapshot` to read the latest complete result or `POST /v1/refresh` to request an asynchronous refresh. Publication is atomic per source. Simultaneous refreshes share one attempt. After success, manual requests wait half the interval up to 30 seconds. After failure, the full interval applies. The last success retains its data, timestamp and sequence. A failed refresh or two elapsed intervals mark it stale. Compare sequence numbers only within the same source, agent and run. See the [API reference](api.md) for status codes.

### Coordinated collection

Use this mode when a second agent should take over background polling even if every API replica is down. The agents need no connection to each other. They use a single writable PostgreSQL primary as their coordinator. The API leader election is independent.

1. Stop any fixed active collector. Upgrade all agents and backends. Configure every candidate with a distinct ID, identical cluster ID, cell, grants and intervals, and access to the same Grid Engine data. Use separate private buffer and journal directories on each host.
2. Run [agent_lease.sql](../../backend/agent_lease.sql) once in a dedicated database or schema. Repeating the script preserves existing leases. Give the agent role schema usage and only SELECT, INSERT and UPDATE on `ageui_collector_lease`. Set the same trusted search path for all candidates. Keep archive credentials separate.
3. Set `AGEUI_COLLECTOR_MODE=coordinated` and supply `AGEUI_COLLECTOR_POSTGRES_DSN` through the agent service environment. Example without a password — `host=pg.example.org dbname=collector user=ageui_collector sslmode=verify-full connect_timeout=2`. Start the agents. A missing DSN prevents startup. An unavailable database or missing table leaves agents waiting. Inspect service logs for coordinator errors.
4. Configure all addresses in `AGEUI_AGENT_URLS`. Start backends once one agent holds the lease and its accounting stream is ready. The backend checks the selected address via `/v1/root` every two seconds in addition to normal probes. It can select the holder at any position. A coordinated standby only serves liveness and diagnostics. Do not mix modes in a pool.

The first successful conditional write wins a nine-second lease for the cluster and cell. Each process uses a fresh random ID and tries every two seconds. The holder stops collection six seconds after the start of its last successful attempt unless it renews. The agent checks both elapsed time and wall time, using the earlier deadline. This leaves three seconds for cancellation. A restart cannot inherit an unexpired lease. A returning agent cannot preempt the new holder. Loss of API connectivity alone does not transfer ownership. If the holder cannot reach Grid Engine but can still renew, stop that agent to force a handover.

A database outage pauses collection after the local deadline. Missing measurements cannot be reconstructed. Buffers are local and unacknowledged batches remain on the old host until it collects again or they expire. Keep old accounting files and journals until checkpoints match. The design assumes one fenced primary, durable lease commits across database failover and stable clocks. Independent writable primaries, clock jumps or suspended hosts can defeat this timing margin. Fence the old host before restoring an older database copy. To return to fixed collection, stop all coordinated agents first.

Run `make test-postgres` to exercise lease loss and simultaneous API and collector failover in disposable databases. In one synthetic run, blocking the lease row and stopping the former holder took 10.28 seconds from the start of the outage to the first buffered sample on the reserve. At a one-second interval the gap was four samples. Neither duplicate polls nor unbuffered results were observed. Actual timing depends on renewal phase and system load.

## Metric buffer

Set `--metric-buffer-dir=/var/lib/ageui/metrics` or `AGEUI_METRIC_BUFFER_DIR` on the active agent. Use a dedicated absolute path on persistent local storage, accessible only to the owner (0700). The agent creates the directory if needed. Enable metric writes on the backend and restart both services. The default is off. Passive and standby agents reject a nonempty path.

SQLite files (0600) separate pending node and queue metrics by cluster, cell and agent ID. Keep these stable across restarts. Queue metrics include job aggregates. Full job snapshots stay in memory. Pending records expire after 24 hours. Cleanup runs on startup, on write and every minute. Allow 1 GiB for the main database plus space for the SQLite journal. Deleted pages remain available for reuse inside the file.

The writing backend (only the HA leader) polls the selected agent over mTLS every 10 seconds, pausing 50 ms between available batches. Each batch holds up to 500 records and 8 MiB of JSON. Acknowledgement follows commit. Retries keep the first sample for the same cluster, kind, name and collection second. Live snapshots continue independently. After failback the backend drains the primary agent’s backlog. Capacity pressure evicts the oldest batches. A full disk can cause new records to be lost. Missing samples remain gaps.

In one local synthetic run of 120 individually committed batches of 500 records, SQLite used 745,472 bytes in 2.55 s. Separate files with directory sync used 983,040 bytes in 1.88 s. Level 1 gzip reduced each batch from 56,244 to 5,976 bytes. SQLite allows eviction and insertion in one atomic transaction. Actual sizes depend on node and queue data.

## Accounting journal

Set `--accounting-journal-dir=/var/lib/ageui/accounting` on the active agent for collection during backend or database outages. The agent creates a private directory (0700) and SQLite file (0600) per cluster, cell and agent ID. Use persistent local storage outside SGE_ROOT. Protect backups like the source accounting file. Keep the path and IDs stable. Before enabling the journal, ensure the source covers existing checkpoints. Upgrade and restart both services. Omitting the path keeps the existing on-demand range reads.

The agent scans at startup and 10 seconds after each pass. It copies the full available file in blocks of up to 4 MiB on first use. Journal requests become available after the first pass. For large files allow this pass to finish before starting the backend. Data and progress commit together. Only LF-terminated records become visible. An incomplete tail is stored until completed. Replaced fragments remain separate and never join the next line.

After a rename the agent drains its open descriptor. It checks size and SHA-256 of the first and last 4096 bytes of the consumed prefix (or the entire prefix if shorter). Matching data resumes at the previous position. On detected truncation or changed content, the agent compares the file with the preceding segment. It skips matching complete lines at the same positions and starts a new segment at the first difference. Identical records at different positions remain distinct, including reruns. The logical journal offset continues in bytes. Invalid UTF-8 bytes in binding fields survive transport. Files created and removed between scans and bytes erased before collection cannot be recovered. Keep the source available during rotation. Changes confined to the middle of the consumed prefix may go undetected.

Archive, inbox and mail confirm their separate positions after database commit. Each resumes from its own database checkpoint. Failover requires matching bytes at the saved boundary. A direct standby may lack earlier segments after rotation. On mismatch processing stops until a compatible source returns. Restore the primary agent with its journal and keep the checkpoints intact.

The journal retains confirmed ranges for bootstrap and recovery. There is no automatic pruning. The default SQLite file limit is 64 GiB. Allow additional room for database overhead and the transaction journal. At capacity, writes stop at the previous checkpoint. Raise the limit and restart the agent before the next rotation. A line exceeding a block without LF also stops collection. Monitor [accounting lag](monitoring.md#grid-engine-agents).
