#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
for browser in google-chrome-stable google-chrome chromium chromium-browser; do
    [[ -z ${AGEUI_TEST_CHROME:-} ]] || break
    if command -v "$browser" >/dev/null; then
        export AGEUI_TEST_CHROME=$(command -v "$browser")
    fi
done
: "${AGEUI_TEST_CHROME:?Set AGEUI_TEST_CHROME to the Chrome or Chromium executable}"
if [[ $1 == screenshot ]]; then
    exec python3 scripts/screenshot.py
fi
log=$(mktemp)
trap 'rm -f "$log"' EXIT
if ! "${GO:-go}" test -count=1 -tags=browser -v ./frontend -run "${RUN:-InBrowser}" >"$log" 2>&1; then
    if [[ ${AGEUI_CHECK_LOG:-} == 1 ]]; then cat "$log"; else tail -40 "$log" | cut -c1-300 >&2; fi
    exit 1
fi
if ! grep -q '^=== RUN' "$log" || grep -q 'no tests to run' "$log"; then
    echo "No browser tests matched RUN" >&2
    exit 1
fi
if [[ ${AGEUI_CHECK_LOG:-} == 1 ]]; then
    cat "$log"
else
    grep -E 'SKIP:|^ok[[:space:]]' "$log"
fi
