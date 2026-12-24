---
name: ageui-documentation
description: Maintain English and Russian AgeUI documentation, API references, configuration examples, and TODO items.
---

# AgeUI — documentation

- Keep `README.md` aligned with `docs/ru/README.md` and match corresponding pages under `docs/en/` and `docs/ru/`. Document actual options, defaults, and restart requirements.
- Verify the HTTP method, route, authorization, response fields, and status codes against the handler. Update both `api.md` files and `frontend/static/api-docs.html`. Use fictional addresses and sample data.
- When a feature, route, or source file moves, update the [English code map](../../../docs/development/code-map.md) and [Russian code map](../../../docs/ru/code-map.md) together. Verify file paths, anchors, and matching API routes. Link new subsystems to representative tests.
- When updating `TODO.md`, check the implementation and tests. Move completed work to the bottom and retain existing identifiers for specific outstanding tasks.
- Run `make docs-check` for local links and simple anchors. Check image paths and consistency between English and Russian examples. Run `git diff --check`. Use `ageui-release` for release notes.
