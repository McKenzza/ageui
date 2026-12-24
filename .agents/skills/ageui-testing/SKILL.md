---
name: ageui-testing
description: Select and run AgeUI tests for Go, Chrome, PostgreSQL, integration, and monitoring.
---

# AgeUI — testing

Run commands from the repository root. Start with `make check-go` and select checks for the affected code. Before running Go tests, ensure any configured `AGEUI_TEST_*_DSN` variables point only to disposable databases. Never print DSN values.

| Area | Command |
| --- | --- |
| Core packages | `go test -count=1 ./...` and `go vet ./...` |
| Concurrent access | `go test -race -count=1 ./backend` with a C compiler available |
| HTTP and local fixtures | `go test -tags=integration -count=1 -v ./tests` |
| Vet, race detection, and integration | `make security-test` |
| Known dependency vulnerabilities | `make govulncheck` |
| Prometheus | `make monitoring-test` with promtool and Python 3 |
| Browser | `go test -tags=browser -count=1 -v ./frontend` |

Set `AGEUI_TEST_CHROME` to the absolute path of Chrome or Chromium. See `frontend/browser_test.go` for scenarios. To test permissions at both viewport sizes, run `go test -tags=browser -count=1 -v ./frontend -run 'TestHistoryInBrowser/.*permissions$'`.

Inspect RUN, PASS, and SKIP lines in verbose output. Empty selections and tests skipped because of missing prerequisites leave behavior unverified. For HA, see `ageui-postgresql`. Reproduce failures in isolation, then rerun the original selection.
