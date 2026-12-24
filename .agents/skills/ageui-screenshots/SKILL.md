---
name: ageui-screenshots
description: Capture AgeUI screenshots in a local browser using synthetic data without connecting to a cluster.
---

# AgeUI — screenshots

[Code map · entry points](../../../docs/development/code-map.md#entry-points)

1. Run `make screenshot VIEW=permissions LOCALE=ru SIZE=390x844 OUT=bin/mobile.png` with the requested options. See `scripts/README.md` for views, defaults, and dependencies. Use separate output paths to keep multiple sizes.
2. Open the PNG. Check data, fonts, language, clipping, and personal information. Share the verified image and label the data as synthetic.
3. For a new view, extend the capture branch in `frontend/testdata/history-browser.js`. Wait for the requested content before signaling readiness. Preserve normal test assertions and avoid production connections.
