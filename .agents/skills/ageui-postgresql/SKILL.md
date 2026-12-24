---
name: ageui-postgresql
description: Work on AgeUI PostgreSQL migrations, history imports, partitions, replicas, and failover.
---

# AgeUI — postgresql

[Code map · storage](../../../docs/development/code-map.md#storage)

- Trace data through `backend/history_postgres.go`, `history_pools.go`, and `history_partitions.go`. Check SQLite archive mode separately. Keep queries and cache keys scoped to the cluster, user, and filters.
- Test migrations on an empty database, an existing schema, and a repeated run. For imports, check month boundaries, batch retries after errors, and consistent read offsets. For replicas, check lag, failure, and fallback to the primary.
- Run `make test-postgres` for a disposable primary and HA integration. See `scripts/README.md` for prerequisites. Check that TestPostgresHA passed. Use a separate isolated setup for standby tests. Never use a production replica.
- For performance comparisons, record sample size, date range, sort order, cache warm-up, and connection pool wait time. Compare query results before and after the change.
