---
name: ageui-i18n
description: Add and verify AgeUI translations and localized date and number formatting.
---

# AgeUI — i18n

[Code map · entry points](../../../docs/development/code-map.md#entry-points)

1. Follow existing patterns in `frontend/static/i18n.js`. Look for reusable keys first. Provide English fallback text before initialization and update rendered content when the language changes.
2. Update `frontend/static/locales/{en,ru,sr,es,hi,zh}.js`. Preserve placeholder names, units, and the meaning of each action. In Russian, use “Отчет” and “Разрешения”.
3. Reuse existing number and time formatters and the profile time zone from `time-zone.js`. Check language changes with a panel open and verify wrapping of long labels.
4. Run `go test -count=1 ./frontend -run '^TestLocalesMatchEnglishKeysAndPlaceholders$'`. This test checks keys and placeholders. Review translation accuracy separately.
