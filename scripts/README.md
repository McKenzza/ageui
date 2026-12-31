# AgeUI development commands

Run from the repository root with GNU Make. Go targets use the compiler version required by the Makefile. For normal tests, keep external test DSNs unset unless they point to disposable databases.

For mTLS, see [agent certificate issuance and renewal](../docs/en/agent.md). Run `python3 scripts/test_agent_certs.py` to test the CLI with temporary keys.

| Command | Scope |
| --- | --- |
| `make check-summary` | Summarize package tests, vet, and Git whitespace checks separately |
| `make test-changed` | Select checks from Git paths (Python 3.9+) |
| `make test-selection` | Exercise selection and Git discovery in a temporary repository |
| `make docs-check` | Check local Markdown links, heading anchors, paired EN/RU pages and language switches |
| `make locales-check` | Compare translation keys and placeholders with English |
| `make test-gridengine` | Compare local and remote results on a two-worker Grid Engine cluster |
| `make test-deployment` | [Isolated Compose deployment](../docs/en/deployment-tests.md) with Chromium and PostgreSQL |
| `make test-kind` | [Kubernetes deployment](../docs/en/deployment-tests.md#kubernetes) with external agents, failover and rollback |
| `make test-integration` | Run Go integration tests with local fixtures |
| `make test` | Uncached Go package tests |
| `make test-rbac` | Backend roles, permission rules, and profile revisions |
| `make check` | Package tests, vet, and staged and unstaged whitespace checks |
| `make test-ui` | Browser scenarios using the local fixtures |
| `make test-ui RUN='TestHistoryInBrowser/.*permissions'` | Permissions on desktop and mobile |
| `bash scripts/test-postgres.sh --bench-admin-card` | Run only the user card benchmark with disposable PostgreSQL and SQLite archives |
| `make test-postgres` | Backend suite and PostgreSQL HA integration against disposable databases |
| `make release-check` | Existing security suite, govulncheck, Git whitespace checks, and changelog presence. No build, tag, or publication. |
| `make screenshot VIEW=permissions LOCALE=ru SIZE=390x844 OUT=bin/mobile.png` | Synthetic local screenshot |

The browser helpers need Bash and Chrome or Chromium on PATH, or an absolute path in `AGEUI_TEST_CHROME`. The screenshot helper also needs Python 3. It serves a temporary copy of the frontend on loopback with mocked API responses. Choose jobs (default), history, overview, nodes, queues, events, reports, settings, audit, users, user-list, admin-check, maintenance, system, agents, or permissions. Locales are en (default), ru, sr, es, hi, and zh. The default viewport is 1366x900. The PNG at `bin/<view>-<locale>.png` or `OUT` is replaced on success.

For PostgreSQL, run as a non-root user with local server tools on PATH or set `PGBIN` to their directory. The helper starts an isolated server in a private directory under /tmp, uses Unix sockets only, overrides inherited test connections, and stops and removes its cluster on exit. It does not create a streaming standby. Tests requiring a standby remain separate.

The card benchmark imports 100,000 synthetic executions in completion order over 1–30 January 2026 UTC, alternating between two logins. It measures the registry lookup and usage for 50,000 executions through the HTTP handler. PostgreSQL serves the registry in every case. The usage tests read PostgreSQL before and after rollup refresh, then a SQLite archive. Each case warms up before five timed requests. Compare `ns/op`, cumulative allocations (`B/op`) and `pool-wait-ns/op` for the selected database pool. These measurements exclude import, rollup construction, network latency and browser rendering.

Browser and PostgreSQL helpers are optional local tools. Existing CI targets remain independent. Run `make test-postgres` separately to cover PostgreSQL when regular tests skip it. The release check needs a C compiler for race detection and network access for vulnerability data.

## Selecting checks

Use `make test-changed PLAN=1` to preview the selection. Run `make test-changed` to execute it. The input combines staged, unstaged, and non-ignored untracked paths. Renames include both names. Tests run on the current working tree, including unstaged edits. An empty selection exits successfully without running tests.

Add `BASE=main` to include committed changes since the merge base with a local ref. For the last commit use `BASE=HEAD~1`. No refs are fetched. An invalid base fails the command.

The rules in `scripts/test_changed.py` combine checks across files. Translations select locale checks, other UI assets select browser tests, and backend edits select package or RBAC tests. PostgreSQL-specific paths add an isolated database run. Markdown and deleted files trigger local link checks. Unknown paths fall back to `make check`. The selector drops narrow checks covered by broader targets. Missing prerequisites fail selected commands.

Selection is a path-based shortcut. Check the plan for indirect dependencies and keep full CI and release checks. The link checker covers inline repository paths and simple Markdown headings outside fenced blocks. It does not fetch external URLs or parse every Markdown extension.

## Compact results

Both `make test-changed` and `make check-summary` print one row per check, elapsed times, and a private temporary directory with one combined stdout/stderr log per target. Logs stay on the local machine until removed or cleaned by the OS. Review them before sharing. Add `VERBOSE=1` to print each log after its check. `PLAN=1` on test-changed creates no logs.

Use `make check-summary CHECKS='test-rbac locales-check docs-check'` to select targets explicitly. Supported names include check (test, vet, diff-check), test-ui, test-postgres, test-rbac, test-integration, test-selection, docs-check, locales-check, monitoring-test, and screenshot. For a browser subset, use `make check-summary CHECKS=test-ui RUN='TestHistoryInBrowser/.*permissions'`.

Checks run sequentially. A failure prints up to six diagnostic lines and causes a nonzero exit after the remaining checks finish. Go skip counts include subtests. PASS with skips means partial coverage. SKIP means only skips were reported and keeps the underlying successful exit status. A Go test command with no matching tests is a failure. Standard CI and release commands keep their original output.

## Continuing in another session

Run `make agent-context` from the AgeUI working tree to see the branch, HEAD, up to eight status entries, three commits, and local notes. This command is read-only. It shows at most 60 lines and 4,000 characters of notes. It works without a handoff file.

Run `make handoff` to initialize a private `HANDOFF.md` from [the template](../HANDOFF.example.md). Replace the prompts with a concise summary and next action. Run the command again after editing or committing. It refreshes only the first generated comment (UTC time, branch, HEAD, and status count). The developer or agent supplies the narrative. A matching snapshot does not prove that file contents are unchanged.

Use `make agent-context` in the next session in the same working tree. Notes are ignored by Git and stay local to that checkout across branch switches. Review them when switching tasks. Other clones receive only the template. Do not put secrets or raw logs in either file.
