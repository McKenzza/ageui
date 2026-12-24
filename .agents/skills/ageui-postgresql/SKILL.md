---
name: ageui-postgresql
description: Work on AgeUI PostgreSQL migrations, history imports, partitions, replicas, and failover.
---

# AgeUI — postgresql

- Trace data through `backend/history_postgres.go`, `history_pools.go`, and `history_partitions.go`. Check SQLite archive mode separately. Keep queries and cache keys scoped to the cluster, user, and filters.
- Test migrations on an empty database, an existing schema, and a repeated run. For imports, check month boundaries, batch retries after errors, and consistent read offsets. For replicas, check lag, failure, and fallback to the primary.
- Use disposable databases with separate directories. Check how each test uses `AGEUI_TEST_POSTGRES_DSN`, `AGEUI_TEST_HISTORY_POSTGRES_DSN`, and `AGEUI_TEST_HA_DSN`. Review standby test prerequisites before running them. Never use a production replica.
- With `AGEUI_TEST_HA_DSN` pointing to an isolated database, run `go test -count=1 -tags=integration -v ./tests -run '^TestPostgresHA$'`. Verify the test ran without a skip. For performance comparisons, record sample size, date range, sort order, cache warm-up, and connection pool wait time. Compare query results before and after the change.
