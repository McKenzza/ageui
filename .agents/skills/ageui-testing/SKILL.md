---
name: ageui-testing
description: Select and run AgeUI tests for Go, Chrome, PostgreSQL, integration, and monitoring.
---

# AgeUI — testing

Find related Go tests in the [code map](../../../docs/development/code-map.md#entry-points). Preview `make test-changed PLAN=1`, then use `make test-changed` for local edits. Add `BASE=main` to include branch changes. Confirm indirect dependencies are covered and use `scripts/README.md` for additional checks. Keep external test DSNs unset unless they refer to disposable databases. Never print DSNs.

- Use `make test` for packages, `make test-rbac` for permissions, and `make check` for tests, vet, and Git whitespace checks.
- Use `make test-ui RUN='TestHistoryInBrowser/.*permissions'` for both permissions layouts. See `frontend/browser_test.go` for other scenarios. Omit RUN for the browser suite.
- Run `make test-postgres` for isolated PostgreSQL and HA. For HTTP integration alone use `go test -tags=integration -count=1 -v ./tests`.
- Use `make security-test` for vet, race, and integration, `make govulncheck` for dependency checks, and `make monitoring-test` for Prometheus.

Confirm that the intended tests ran. Investigate skips and reproduce failures individually before rerunning the affected group.
