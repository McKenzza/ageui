# Project structure

- `backend/` contains the Go API, OpenLDAP authentication, session handling, and Grid Engine job and queue snapshots, and the history index.
- `frontend/static/` contains the HTML, CSS, and JavaScript. A separate web server can serve these files by proxying `/api/` to the backend and routing `/login` to `login.html`.
- `frontend/static/locales/` contains the UI translations. The UI supports English, Russian, Serbian (Latin), and Hindi. English is the default. The browser remembers the user's selection.
- `frontend/main.go` serves the static files locally and proxies API requests when running the project as two binaries.

- `tests/` contains end-to-end HTTP tests with local LDAP and Grid Engine fixtures.
