---
name: ageui-commit
description: Create AgeUI commits using Conventional Commits when the user requests a commit.
---

# AgeUI — commit

1. Inspect `git status --short`, `git diff`, `git diff --cached`, and `git log -5 --oneline`. Identify the scope of the task and any changes the user has already staged.
2. Check relevant test results. Use `make check` for general verification when needed. Stage specific paths or hunks. Leave unrelated staged changes intact and exclude them from the commit.
3. Run `git diff --cached --check` and review the proposed commit, including new files. Write the subject in English, following examples such as `feat(auth): expose effective permissions`, `fix(history): preserve accounting offsets`, or `docs(todo): update the roadmap`. Explain the motivation and significant behavior changes in the body.
4. After committing, check `git show --stat -1` and `git status --short`. Report the short SHA and any remaining changes. Push only when requested.
