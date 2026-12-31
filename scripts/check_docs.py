"""Check repository-local inline Markdown links and bilingual navigation."""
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


def links(path):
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
            yield line_no, href, target, url.fragment


def errors(path, files=None):
    targets = set()
    for line_no, href, target, fragment in links(path):
        targets.add(target)
        if not target.is_relative_to(ROOT) or not target.exists():
            yield f"{path}:{line_no}: missing target {href}"
        elif fragment and target.suffix == ".md" and unquote(fragment) not in anchors(target):
            yield f"{path}:{line_no}: missing heading {href}"

    if files is None:
        return
    for lang, other in (("en", "ru"), ("ru", "en")):
        folder = Path("docs") / lang
        if not path.is_relative_to(folder):
            continue
        counterpart = Path("docs") / other / path.relative_to(folder)
        if counterpart not in files:
            yield f"{path}: missing translation {counterpart}"
        elif counterpart.resolve() not in targets:
            yield f"{path}: missing language switch to {counterpart}"
        if path == folder / "README.md":
            for page in sorted(files):
                if page != path and page.is_relative_to(folder) and page.resolve() not in targets:
                    yield f"{path}: missing index link to {page}"


if __name__ == "__main__":
    os.chdir(ROOT)
    data = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others",
                                    "--exclude-standard", "--", "*.md"])
    paths = {Path(os.fsdecode(p)) for p in data.split(b"\0") if p}
    files = {p for p in paths if p.is_file() and not p.is_symlink()}
    issues = [e for p in sorted(files) for e in errors(p, files)]
    for index in (Path("docs/en/README.md"), Path("docs/ru/README.md")):
        if index not in files:
            issues.append(f"Missing documentation index {index}")
    if issues:
        sys.exit("\n".join(issues))
    print(f"Checked EN/RU navigation and local links in {len(files)} Markdown files.")
