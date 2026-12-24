---
name: ageui-development
description: Develop AgeUI features in Go and JavaScript, change APIs and configuration, or fix regressions.
---

# AgeUI — development

1. Find a similar implementation and its tests. Trace data from route registration in `backend/main.go` through the handler to the consumer in `frontend/static/`. Consult `docs/en/structure.md` and `docs/en/configuration.md` and their Russian counterparts.
2. Establish a reproducible scenario. For a new field, define how older clients handle it and how new clients handle responses without it. For a new setting, check the flag, environment variable, default, and invalid input.
3. Pass the request context to storage operations. Bound the runtime and data volume of background work. With multiple API instances, check which instance performs background writes and what happens after a leadership change.
4. Test loading, empty results, errors, and filter changes while a request is pending. Use `ageui-i18n` for UI text and `ageui-security` for access control.
5. Run relevant checks from `ageui-testing`. For a standard build, run `make check-go` and `make`. The binaries are `bin/ageui-backend` and `bin/ageui-frontend`.
