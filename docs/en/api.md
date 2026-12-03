# API

- `POST /api/login` accepts `username` and `password` as `application/x-www-form-urlencoded` fields. On success it returns `204` and sets a session cookie.
- `POST /api/logout` ends the session, clears the cookie, and returns `204`.
- `GET /api/jobs` returns the job list as JSON for a valid session, or `401` when sign-in is required.

API errors return JSON with a stable `code` and a Russian `error` message. For POST requests, the `Origin` header must match `AGEUI_ORIGIN`.
