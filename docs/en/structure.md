# Project structure

[Documentation](README.md) · [На русском](../ru/structure.md)

[Code map](code-map.md) · Find routes, handlers, UI modules, and tests by feature.

- `backend/` contains the Go API, OpenLDAP authentication, session handling, and Grid Engine job and queue snapshots, and the history index.
- `backend/agent_*.go` contains the [Grid Engine agent](agent.md) and mTLS client. `make agent` selects the `backend/main_agent.go` entry point.
- `frontend/static/` contains the HTML, CSS, and JavaScript. A separate web server can serve these files by proxying `/api/` to the backend and routing `/login` to `login.html`.
- `frontend/static/locales/` contains the UI translations. The UI supports English, Russian, Serbian, Hindi, Spanish, and Simplified Chinese. English is the default. The language picker supports search and saves the selection in the browser.
- `frontend/main.go` serves the static files locally and proxies API requests when running the project as two binaries.

- `tests/` contains end-to-end HTTP tests with a local LDAP fixture. The static Grid Engine fixtures are in `tests/testdata/grid-engine/`; the runtime accounting records are generated in a temporary directory.
- Go unit tests sit alongside the packages they cover. Browser tests and their fixtures sit in `frontend/` and `frontend/testdata/`.
