"""Validate the dashboard layout and parse each PromQL query with promtool."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile


def main():
    dashboard = json.loads(Path(__file__).with_name("ageui.json").read_text())
    ids = set()
    cells = set()
    rules = []
    for panel in dashboard["panels"]:
        pid = panel["id"]
        if pid in ids:
            raise ValueError(f"duplicate panel ID {pid}")
        ids.add(pid)
        grid = panel["gridPos"]
        for y in range(grid["y"], grid["y"] + grid["h"]):
            for x in range(grid["x"], grid["x"] + grid["w"]):
                if not 0 <= x < 24 or (x, y) in cells:
                    raise ValueError(f"invalid layout for {panel['title']}")
                cells.add((x, y))
        if panel["type"] == "row":
            continue
        for target in panel["targets"]:
            expr = target["expr"].replace("$__rate_interval", "5m")
            expr = expr.replace("$job", "ageui-backend").replace("$instance", ".*")
            if "$" in expr:
                raise ValueError(f"unknown variable in {expr}")
            rules.append({"record": f"panel_{pid}_{target['refId']}", "expr": expr})
    if not rules:
        raise ValueError("dashboard contains no queries")
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / "queries.yml"
        path.write_text(json.dumps({"groups": [{"name": "dashboard", "rules": rules}]}))
        subprocess.run([sys.argv[1], "check", "rules", path], check=True)


if __name__ == "__main__":
    main()
