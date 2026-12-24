---
name: ageui-ui
description: Update AgeUI components, layouts, themes, charts, and mobile navigation.
---

# AgeUI — ui

[Code map · cluster views](../../../docs/development/code-map.md#cluster)

- Start with `frontend/static/index.html`, `style.css`, and the relevant JavaScript module. Reuse existing color variables, Semantic UI, shared components, and dialog handlers. Preserve compact mode.
- Give icon buttons a localized accessible name. Follow the reset filters button for tooltip behavior. Check pointer exit, keyboard focus, and focus restoration after closing a dialog.
- For navigation changes, check the saved start tab, the mobile More menu, and restricted sections. For filter changes, check reset, named filter sets, and pagination returning to the first page.
- Check light and dark themes, long Russian labels, and widths of 390 and 1366 px. Verify the page does not scroll horizontally. Reproduce Firefox issues in Firefox when available. Use `make screenshot` as described in `ageui-screenshots`.
