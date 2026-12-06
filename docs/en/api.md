# API

- `POST /api/login` accepts `username` and `password` as `application/x-www-form-urlencoded` fields. On success it returns `204` and sets a session cookie.
- `POST /api/logout` ends the session, clears the cookie, and returns `204`.
- `GET /api/jobs` returns a JSON array containing only jobs whose Grid Engine owner matches the LDAP username in the session. An empty list is returned as `[]`. If a snapshot refresh fails, the response contains the last available list and the `X-AgeUI-Jobs-Stale: true` header. Requests without a valid session receive `401`.
- `POST /api/jobs/refresh` requests a fresh snapshot and returns jobs in the same format as `GET /api/jobs`. Concurrent requests share one `qstat` invocation.
- `GET /api/jobs/<id>` returns an array of `{name, value}` fields from `qstat -j` for one job. The job must belong to the session user both in the shared snapshot and in the live result. Optional fields appear when Grid Engine reports them. The endpoint returns `404` if the job is outside the user’s snapshot or the live record cannot be verified, and `502` if the query fails.
- `GET /api/jobs/history` reads recent completed records from the active `$SGE_ROOT/$SGE_CELL/common/accounting`. The backend indexes record offsets for the last 32 MiB by default. List and detail requests share that index. The first request or a file rotation builds it from the window. Appends update it from the last complete record while old offsets are dropped as the window advances. Requests then read only the matching records needed for the response. Change the window with the backend flag `--accounting-tail-bytes` (4–512 MiB). Timestamps in responses are Unix seconds. Each job is represented by its most recently written record, including for arrays and retries. The response has `jobs`, optional `next_cursor` and `truncated`. Query parameters are `limit` (10, 20 by default, or 50) and `cursor`. If a cursor falls outside the current window, restart from the first page after `409`. Rotated files are outside the history window.
- `GET /api/jobs/history/<id>?submission_time=<unix_seconds>` returns `{name, value}` fields from the latest matching accounting record for the session user, within the same bounded window. The submission time from the history list distinguishes reused job IDs. A missing or inaccessible record returns `404`.
- `GET /api/queues` returns the cluster queue names read from Grid Engine files for a valid session. It returns `[]` if those files are unavailable.

API errors return JSON with a stable `code` and a Russian `error` message. For POST requests, the `Origin` header must match `AGEUI_ORIGIN`.

Successful responses also include `X-AgeUI-Username` (the percent-encoded signed-in username) and `X-AgeUI-Build` (the backend build identifier). The jobs list and refresh responses also include `X-AgeUI-Jobs-Updated-At`, the UTC RFC 3339 timestamp of the last successful snapshot. It remains unchanged when a refresh fails.

Job ownership comes only from the server-side session established after LDAP password verification. Request parameters, bodies, and username headers cannot select another owner. The backend runs `qstat` as its own system account and filters the shared snapshot before returning it.

Each job has a cluster queue name in `queue` and an execution host in `node`, parsed from its `queue@host` instance. When Grid Engine has not assigned or reported a host, `node` is `null`.
