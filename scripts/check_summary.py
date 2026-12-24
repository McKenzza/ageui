"""Run independent local checks with short diagnostics and private per-run logs."""
from collections import deque
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

# Only independent local verification targets. Never invoke arbitrary Make goals.
DEFAULT = ("test", "vet", "diff-check")
ALLOWED = {*DEFAULT, "test-ui", "test-postgres", "test-rbac", "test-integration",
           "test-selection", "docs-check", "locales-check", "monitoring-test", "screenshot"}
GO_TESTS = {"test", "test-ui", "test-rbac", "test-postgres", "test-integration", "locales-check"}
FAILURE = re.compile(r"--- FAIL:|^FAIL\b|^panic:|^fatal:|error:|\.go:\d+:|^Traceback|^AssertionError:", re.I)


def inspect_log(path):
    skipped = passed = 0
    excerpt = []
    tail = deque(maxlen=6)
    with path.open(errors="replace") as log:
        for raw in log:
            line = raw.strip()[:300]
            if not line:
                continue
            skipped += line.startswith("--- SKIP:")
            passed += line.startswith("--- PASS:")
            tail.append(line)
            if len(excerpt) < 6 and FAILURE.search(line):
                excerpt.append(line)
    return passed, skipped, excerpt or list(tail)


def run(targets, make_args=()):
    goals = dict.fromkeys(goal for name in targets for goal in (DEFAULT if name == "check" else [name]))
    invalid = goals.keys() - ALLOWED
    if invalid or not goals:
        sys.exit("Choose checks from: check " + " ".join(sorted(ALLOWED)))
    started = time.monotonic()
    directory = Path(tempfile.mkdtemp(prefix="ageui-checks-"))
    print(f"AgeUI checks   Logs: {directory}", flush=True)
    failed = False
    for goal in goals:
        path = directory / (goal + ".log")
        before = time.monotonic()
        with path.open("wb") as log:
            result = subprocess.run(["make", "--no-print-directory", *make_args,
                                     "AGEUI_CHECK_LOG=1", goal],
                                    stdout=log, stderr=subprocess.STDOUT)
        passed, skipped, excerpt = inspect_log(path)
        status = "PASS"
        note = f"  ({skipped} skipped)" if skipped else ""
        if result.returncode:
            status = "FAIL"
            failed = True
        elif goal in GO_TESTS and not passed:
            if skipped:
                status = "SKIP"
            else:
                status = "FAIL"
                failed = True
                excerpt = ["No Go tests matched. Check the filter and test flags."]
        print(f"  {goal:<18} {status}  {time.monotonic() - before:6.2f}s{note}", flush=True)
        if os.getenv("VERBOSE") == "1":
            with path.open(errors="replace") as log:
                for line in log:
                    print(line, end="")
        elif status == "FAIL":
            for line in excerpt:
                print("    " + line)
    print(f"Total: {time.monotonic() - started:.2f}s")
    return int(failed)


if __name__ == "__main__":
    os.chdir(Path(__file__).resolve().parents[1])
    sys.exit(run((os.getenv("CHECKS") or "check").split()))
