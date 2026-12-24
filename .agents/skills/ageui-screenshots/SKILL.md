---
name: ageui-screenshots
description: Capture AgeUI screenshots in a local browser using synthetic data without connecting to a cluster.
---

# AgeUI — screenshots

1. Choose a scenario in `frontend/browser_test.go` and `frontend/testdata/history-browser.js`. Use `TestHistoryInBrowser` as a model for the local server. For the login page, see `TestOIDCInBrowser`.
2. Copy `frontend/static` into a temporary directory. Copy `history-browser.js` there and load it immediately after `<head>` in the temporary `index.html`, before application modules. Set the desired language in the fixture before startup, for example `localStorage.setItem("ageui.language","ru")` for Russian.
3. In the temporary fixture, insert `return` once the requested view is ready to prevent subsequent test actions. For `/?test=permissions`, return after waiting for `#permissions-list` to become visible. To show a typical profile, replace the fixture's edge cases with a consistent set of boolean permissions.
4. Serve only the temporary static files over HTTP on `127.0.0.1`. Use a separate temporary Chrome profile. Set `URL` to the local page and `OUT` to an empty temporary directory outside the web root.

```sh
"$AGEUI_TEST_CHROME" --headless --user-data-dir="$OUT/profile" \
  --window-size=1366,960 --virtual-time-budget=3000 \
  --screenshot="$OUT/ageui.png" "$URL"
```

5. Open the PNG and check fonts, language, window boundaries, and the absence of personal data. For mobile, check 390×844. For a long panel, scroll and capture a second image. Stop the local server, share the screenshots with the user, and identify the data as synthetic.
