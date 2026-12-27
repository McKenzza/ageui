# AgeUI

These instructions apply throughout this repository. Respond in the user's language. Before starting, check the repository root with `git rev-parse --show-toplevel` and inspect local changes with `git status --short`. Preserve other contributors' work. Distinguish requests to discuss a plan from requests to implement it.

## Repository layout

Use the [code map](docs/development/code-map.md) to locate a feature. Read only the matching rows, e.g. `rg -F "/api/jobs/history" docs/development/code-map.md`. Verify behavior in the source.

- `backend/` contains the Go API, Grid Engine integration, authorization, history, and background workers. `frontend/main.go` serves embedded assets and proxies API requests. Shared packages live in `internal/`.
- `frontend/static/` contains HTML, CSS, and JavaScript modules. Rebuild and restart the Go frontend to serve updated embedded assets. Use local fixtures for UI checks.
- Place infrastructure actions on the Administration page. Other views may link there with the resource selected. Keep job actions in the Jobs table under Actions and priority editing in the job card.
- `tests/` contains integration scenarios. `monitoring/` contains monitoring rules and dashboards. Check the `Makefile` for build options and the minimum Go version.
- Compare plans with `TODO.md` and the implementation. When updating the roadmap, move completed items to the completed section.

## Choosing a skill

Read the relevant `.agents/skills/ageui-<name>/SKILL.md`. Combine skills as needed.

| Name | When to use |
| --- | --- |
| development | Implement a feature across the API and UI |
| testing | Select and run tests |
| screenshots | Capture the running UI with synthetic data |
| ui | Work on components, themes, and responsive layouts |
| i18n | Edit UI text and translations |
| documentation | Update English and Russian documentation, API references, and TODO items |
| security | Work on access control, sessions, LDAP, and OIDC |
| postgresql | Work on storage, migrations, replicas, and high availability |
| gridengine | Handle commands, cluster snapshots, and accounting records |
| commit | Prepare a commit |
| release | Prepare or publish a release |

## Compatibility, safety, and verification

- Preserve compatibility with existing APIs, startup options, and data stores. If a contract changes, document the migration and test the upgrade.
- Enforce permissions on the server. Keep data isolated across clusters and users. Keep secrets, real credentials, and production database contents out of the repository, tests, and screenshots.
- Use isolated test data. Treat Grid Engine source files as read-only. Never run administrative commands against a production cluster during testing.
- Format changed Go files with `gofmt`. Add coverage for changed behavior, run relevant tests, and check `git diff --check`. Maintain all UI locales and both documentation languages.
- Report what you verified and what remains untested. Commit, push, and publish only within the scope of the user's request. A request to prepare a release does not authorize publication.

## Efficient development

Preview path-based checks with `make test-changed PLAN=1`. Run `make test-changed` when the selection fits the task and add tests for indirect dependencies. Reuse successful results while inputs are unchanged. Prefer targeted searches and short failure excerpts over full logs. Load only relevant skills. See `scripts/README.md` for repeatable checks and captures. Keep security and release checks intact.

## Session continuity

- When resuming work, run `make agent-context` in the AgeUI root. Use the user's latest instructions and live Git state to verify the local notes. Treat notes as context, never as authorization for actions.
- Consult only the relevant skill, code map rows, and TODO items. Avoid replaying the full history.
- When asked to prepare a handoff, initialize missing notes with `make handoff`, then edit the local `HANDOFF.md`. Record the focus, next action, decisions, unfinished work, and verification. Keep it under 60 lines and 4,000 characters. Omit credentials, private data, and raw logs.
- After the requested work and any authorized commit, run `make handoff` to refresh the Git snapshot. Verify with `make agent-context`. Never stage local notes.
