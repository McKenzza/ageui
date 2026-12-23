# AgeUI architecture

[Configuration](configuration.md) · [На русском](../ru/architecture.md) · [Infrastructure requirements](infrastructure.md)

Arrows point from the caller to the service or storage it accesses. Responses travel back over the same connections. Blue marks the web request path, green the AgeUI API, orange storage and purple external systems. LB stands for load balancer.

| Deployment | When to choose it | What happens if a backend fails |
| --- | --- | --- |
| [1. Single server](../architecture/01-single.svg) | Try AgeUI and inspect current cluster activity | The API is unavailable until restart. Users must sign in again. |
| [2. Local history](../architecture/02-local-history.svg) | Retain history, metrics and shared links | Data stays on disk. Users must sign in again after restart. |
| [3. Two pairs](../architecture/03-ha-pairs.svg) | Keep serving users after losing one application server | The load balancer routes requests to the surviving pair. |
| [4. Independent pools](../architecture/04-scale.svg) | Scale the frontend and backend separately | The remaining ready replicas serve API requests. |

## 1. Single server without a database

![A browser connects to two AgeUI processes on one server with access to LDAP and Grid Engine](../architecture/01-single.svg)

Run both AgeUI processes on a single Grid Engine submit host. The backend runs Grid Engine commands and reads the tail of the `accounting` file. For a local trial, keep `AGEUI_DB_DRIVER=none` and leave `AGEUI_HISTORY_ARCHIVE_DIR` unset. Configure HTTPS for remote access.

## 2. Two servers with local job history

![The web server connects over HTTPS to an API server with SQLite and a local history archive](../architecture/02-local-history.svg)

With separate servers, only the backend needs access to Grid Engine. You can also use this storage layout on a single host. To collect metrics, set `AGEUI_DB_DRIVER=sqlite`, specify the database file in `AGEUI_DB_SQLITE_PATH` and set `AGEUI_METRICS_WRITE=true`.

Set `AGEUI_HISTORY_ARCHIVE_DIR` to a persistent directory. Back up the entire directory, including the history index and compressed blocks. AgeUI reads the original `accounting` file without modifying it.

## 3. Two replicas with shared state

![Two frontend and backend pairs share PostgreSQL and the accounting source](../architecture/03-ha-pairs.svg)

Enable [high availability](configuration.md#multiple-replicas) on both backends. Both pairs serve requests. Configure the external load balancer to check `GET /api/readyz` through each frontend. Route traffic to either role when the probe returns `200`. Remove a pair from rotation on `502`, `503` or connection failure. A request in progress may fail during a switch. Avoid automatically retrying requests that modify jobs.

PostgreSQL 14 or later stores sessions, per-minute quotas, snapshots, metrics, events, shared links and full job history. Both replicas read the same `accounting` file at the same path. A PostgreSQL advisory lock determines which backend runs background tasks. If the leader fails, the standby resumes import from the saved checkpoint. Do not run a separate importer against the same source.

## 4. Independent scaling and high availability

![Two load balancers route traffic to independent frontend and backend pools backed by redundant services](../architecture/04-scale.svg)

Point `AGEUI_BACKEND_URL` on each frontend at the API load balancer. Use the same public `AGEUI_ACCESS_URL` on all instances. Configure the public load balancer to check `/healthz` on each frontend and the internal load balancer to check `/api/readyz` on each backend. Use `/api/healthz` to monitor the path through the frontend to the backend. See [API health checks](api.md).

Adding backend replicas increases API capacity. One leader continues to poll Grid Engine, collect metrics and import history. Provide redundancy separately for the load balancers, PostgreSQL with a single writable primary, the accounting source, LDAP and Grid Engine. Store backups outside the working volume.

## Test coverage

Failover tests used local AgeUI processes, LDAP and Grid Engine fixtures and a dedicated PostgreSQL instance. The tests did not cover external load balancers, database failover or distributed storage. Deployments 3 and 4 require a build with HA support, introduced after v1.3.0.
