---
name: ageui-gridengine
description: Work on AgeUI integration with Grid Engine, accounting records, qstat, qconf, queues, and nodes.
---

# AgeUI — gridengine

[Code map · Grid Engine jobs](../../../docs/development/code-map.md#jobs)

- Review `backend/gridengine.go` and `tests/testdata/grid-engine`. Reproduce issues with local fixtures, synthetic records, and a temporary `SGE_ROOT`. Leave production accounting files and cluster configuration untouched.
- Preserve fully qualified hostnames in identifiers. Shorten them only for display. Distinguish queues, individual `queue@host` instances, and nodes. Do not assume custom complex values exist.
- For accounting changes, inspect `backend/history.go` and the relevant import path. Cover seconds and milliseconds, array jobs, incomplete trailing lines, invalid UTF-8 in binding fields, and jobs that finish months later. Calculate offsets from the original bytes.
- Add a regression test alongside the parser and an integration scenario where appropriate. Compare the list, detail card, and report for the same record. Check behavior when the source is unavailable.
