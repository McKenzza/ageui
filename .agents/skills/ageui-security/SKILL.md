---
name: ageui-security
description: Work on AgeUI RBAC, API permissions, profiles, LDAP, OIDC, and sessions.
---

# AgeUI — security

1. Check permissions in `backend/permissions.go`, assignments in `app_roles.go`, Grid Engine roles in `grid_roles.go`, and overrides in `permission_store.go`. Use the cluster and the user identity from the verified session. Matching email addresses alone do not establish account identity.
2. Apply shared server-side permission checks and verify object ownership where applicable. Check reads, changes, and shared-link access separately. If authorization checks fail, do not grant new access.
3. Preserve Origin checks for state changes, session protections, and request limits. Keep cookies, tokens, passwords, and connection strings out of logs.
4. Keep permissions consistent with `backend/profile.go` and `frontend/static/permissions.js`. Check revision changes, revocation during an active session, and API denial even when a button remains visible.
5. With local fixtures, run `go test -count=1 -v ./backend -run 'Test(AppRoles|GridRoles|Permission|BuiltinPermissions|ProfilePermissions)'`. See `ageui-postgresql` and `ageui-testing` for database and browser checks.
