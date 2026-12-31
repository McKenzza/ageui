"""Select local Make targets from Git paths. Always run against the working tree."""
import os
import subprocess
import sys
import tempfile
from pathlib import Path

import check_summary


def git_paths(*args):
    data = subprocess.check_output(["git", *args, "-z"])
    return {os.fsdecode(p) for p in data.split(b"\0") if p}


def changed(base=""):
    diff = ("diff", "--name-only", "--no-renames", "--no-ext-diff")
    paths = git_paths(*diff) | git_paths(*diff, "--cached")
    paths.update(git_paths("ls-files", "--others", "--exclude-standard"))
    if base:
        commit = subprocess.check_output(
            ["git", "rev-parse", "--verify", "--end-of-options", base + "^{commit}"],
            text=True,
        ).strip()
        paths.update(git_paths(*diff, commit + "...HEAD"))
    return paths


def select(paths, deleted=()):
    targets = set()
    for path in paths:
        name = Path(path).name
        if path.endswith(".md") or path.startswith("docs/"):
            targets.add("docs-check")
        elif path.startswith("frontend/static/locales/"):
            targets.add("locales-check")
        elif path.startswith(("frontend/static/", "frontend/testdata/")) or name == "browser_test.go":
            targets.add("test-ui")
            if name == "permissions.js":
                targets.add("test-rbac")
            if name in ("permissions.js", "i18n.js", "index.html"):
                targets.add("locales-check")
        elif path.startswith("backend/"):
            if name.removesuffix(".go").removesuffix("_test") in (
                    "permissions", "permission_store", "app_roles", "grid_roles") and name.endswith(".go"):
                targets.add("test-rbac")
            else:
                targets.add("test")
            if (path.startswith("backend/migrations/") or "postgres" in name
                    or name.startswith(("ha.", "ha_", "audit", "admin_actions", "history_pools", "history_partitions",
                                        "history_maintenance", "permission_store", "app_roles"))):
                targets.add("test-postgres")
        elif path.startswith("tests/"):
            targets.add("test-integration")
            if name == "ha_test.go":
                targets.add("test-postgres")
        elif path.startswith("monitoring/"):
            targets.add("monitoring-test")
        elif path in ("scripts/check_docs.py", "scripts/test_check_docs.py"):
            targets.add("docs-check")
        elif path in ("scripts/test_changed.py", "scripts/test_selection.py", "scripts/check_summary.py", "scripts/agent_context.py"):
            targets.add("test-selection")
        elif path == "scripts/test-postgres.sh":
            targets.add("test-postgres")
        elif path == "scripts/browser.sh":
            targets.update(("test-ui", "screenshot"))
        elif path == "scripts/screenshot.py":
            targets.add("screenshot")
        else:
            targets.add("check")
            if path == "Makefile":
                targets.add("test-selection")
    if deleted:
        targets.add("docs-check")  # Code maps link to source files.
    if "check" in targets:
        targets.discard("test")
    if targets & {"test", "check"}:
        targets -= {"test-rbac", "locales-check"}
    if "test-postgres" in targets:
        targets.discard("test-rbac")
    return sorted(targets)


def main():
    os.chdir(Path(__file__).resolve().parents[1])
    paths = changed(os.getenv("BASE"))
    targets = select(paths, {p for p in paths if not Path(p).exists()})
    if not targets:
        print("No changes detected.")
        return
    print(f"Changed paths: {len(paths)}. Checks: {' '.join(targets)}", flush=True)
    if os.getenv("PLAN") == "1":
        return
    # Avoid inheriting a narrow browser test filter or a screenshot destination.
    with tempfile.TemporaryDirectory() as tmp:
        sys.exit(check_summary.run(targets, ["RUN=InBrowser", f"OUT={tmp}/capture.png"]))


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as error:
        sys.exit(error.returncode)
