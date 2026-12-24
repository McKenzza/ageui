"""Combine current Git state with bounded, private handoff notes."""
import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import subprocess
import tempfile

NOTES = Path("HANDOFF.md")
STAMP = "<!-- ageui-handoff "
MAX_LINES = 60
MAX_CHARS = 4000


def git(*args):
    return subprocess.check_output(["git", *args], text=True, errors="replace").rstrip("\n")


def snapshot():
    branch = git("branch", "--show-current") or "(detached)"
    head = git("rev-parse", "--short", "HEAD")
    paths = git("status", "--short", "--untracked-files=normal").splitlines()
    state = f"{len(paths)} status entries" if paths else "clean"
    return f"{branch} @ {head} | {state}", paths


def notes():
    if NOTES.is_symlink():
        raise SystemExit("Refusing to follow a HANDOFF.md symlink.")
    if not NOTES.exists():
        return None
    with NOTES.open(encoding="utf-8", newline="") as stream:
        first = stream.readline()
        if first.startswith(STAMP) and first.rstrip().endswith(" -->"):
            return first[len(STAMP):].rstrip()[:-4], stream.read()
        return "", first + stream.read()


def save():
    if subprocess.run(["git", "check-ignore", "-q", "--", str(NOTES)]).returncode:
        raise SystemExit("HANDOFF.md must be ignored and untracked.")
    existing = notes()
    body = existing[1] if existing else Path("HANDOFF.example.md").read_text()
    state, _ = snapshot()
    now = datetime.now(timezone.utc).isoformat(timespec="seconds")
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=".", delete=False) as tmp:
        tmp.write(f"{STAMP}{now} | {state} -->\n")
        tmp.write(body)
    os.replace(tmp.name, NOTES)
    print("Saved Git snapshot in HANDOFF.md. Review the notes with make agent-context.")


def show():
    state, paths = snapshot()
    print("AgeUI |", state)
    for line in paths[:8]:
        print(line[:160])
    if len(paths) > 8:
        print(f"... {len(paths) - 8} more entries")
    for line in git("log", "-3", "--format=%h %s").splitlines():
        print(line[:120])
    current = notes()
    if current is None:
        print("No local handoff. Run make handoff to initialize HANDOFF.md.")
        return
    stamp, body = current
    if stamp:
        print("Saved:", stamp)
        if not stamp.endswith(" | " + state):
            print("Git state differs from the snapshot. Verify the notes before resuming.")
    lines = body.splitlines()
    print("\n".join(lines[:MAX_LINES])[:MAX_CHARS])
    if len(lines) > MAX_LINES or len(body.rstrip("\n")) > MAX_CHARS:
        print("[Truncated. See HANDOFF.md for the remaining notes.]")


if __name__ == "__main__":
    os.chdir(Path(__file__).resolve().parents[1])
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["agent-context", "handoff"])
    args = parser.parse_args()
    save() if args.action == "handoff" else show()
