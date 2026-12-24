# AgeUI development commands

Run from the repository root with GNU Make. Go targets use the compiler version required by the Makefile. For normal tests, keep external test DSNs unset unless they point to disposable databases.

| Command | Scope |
| --- | --- |
| `make test` | Uncached Go package tests |
| `make test-rbac` | Backend roles, permission rules, and profile revisions |
| `make check` | Package tests, vet, and staged and unstaged whitespace checks |
| `make test-ui` | Browser scenarios using the local fixtures |
| `make test-ui RUN='TestHistoryInBrowser/.*permissions'` | Permissions on desktop and mobile |
| `make test-postgres` | Backend suite and PostgreSQL HA integration against disposable databases |
| `make release-check` | Existing security suite, govulncheck, Git whitespace checks, and changelog presence. No build, tag, or publication. |
| `make screenshot VIEW=permissions LOCALE=ru SIZE=390x844 OUT=bin/mobile.png` | Synthetic local screenshot |

The browser helpers need Bash and Chrome or Chromium on PATH, or an absolute path in `AGEUI_TEST_CHROME`. The screenshot helper also needs Python 3. It serves a temporary copy of the frontend on loopback with mocked API responses. Choose jobs (default), history, overview, nodes, queues, events, reports, settings, or permissions. Locales are en (default), ru, sr, es, hi, and zh. The default viewport is 1366x900. The PNG at `bin/<view>-<locale>.png` or `OUT` is replaced on success.

For PostgreSQL, run as a non-root user with local server tools on PATH or set `PGBIN` to their directory. The helper starts an isolated server in a private directory under /tmp, uses Unix sockets only, overrides inherited test connections, and stops and removes its cluster on exit. It does not create a streaming standby. Tests requiring a standby remain separate.

Browser and PostgreSQL helpers are optional local tools. Existing CI targets remain independent. Run `make test-postgres` separately to cover PostgreSQL when regular tests skip it. The release check needs a C compiler for race detection and network access for vulnerability data.
