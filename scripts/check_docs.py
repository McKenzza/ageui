"""Check repository-local inline Markdown links and simple heading anchors."""
import os
import re
import subprocess
import sys
from functools import lru_cache
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]


@lru_cache(None)
def anchors(path):
    headings = re.findall(r"^#+[ \t]+(.+)$", path.read_text(), re.M)
    return {re.sub(r"[^\w -]", "", h.lower().strip()).replace(" ", "-") for h in headings}


def errors(path):
    fenced = False
    for line_no, line in enumerate(path.read_text().splitlines(), 1):
        if line.lstrip().startswith(("```", "~~~")):
            fenced = not fenced
        if fenced:
            continue
        for href in re.findall(r"\]\(([^)\s]+)\)", line):
            url = urlsplit(href)
            if url.scheme or url.netloc:
                continue
            target = (path.parent / unquote(url.path)).resolve() if url.path else path.resolve()
            if not target.is_relative_to(ROOT) or not target.exists():
                yield f"{path}:{line_no}: missing target {href}"
            elif url.fragment and target.suffix == ".md" and unquote(url.fragment) not in anchors(target):
                yield f"{path}:{line_no}: missing heading {href}"


if __name__ == "__main__":
    os.chdir(ROOT)
    data = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others",
                                    "--exclude-standard", "--", "*.md"])
    paths = {Path(os.fsdecode(p)) for p in data.split(b"\0") if p}
    files = sorted(p for p in paths if p.is_file() and not p.is_symlink())
    issues = [e for p in files for e in errors(p)]
    if issues:
        sys.exit("\n".join(issues))
    print(f"Checked local links in {len(files)} Markdown files.")
