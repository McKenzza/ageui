"""Capture a local AgeUI browser fixture without starting a backend."""
import os
import re
import shutil
import subprocess
import tempfile
import threading
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

view = os.getenv("VIEW") or "jobs"
locale = os.getenv("LOCALE") or "en"
size = os.getenv("SIZE") or "1366x900"
output = Path(os.getenv("OUT") or f"bin/{view}-{locale}.png")
if view not in ("jobs", "history", "audit", "users", "user-list", "admin-check", "maintenance", "system", "agents", "settings", "permissions", "nodes", "queues", "events", "reports", "overview"):
    raise SystemExit("Unsupported VIEW")
if locale not in ("en", "ru", "es", "hi", "sr", "zh"):
    raise SystemExit("Unsupported LOCALE")
if not re.fullmatch(r"[1-9][0-9]{2,3}x[1-9][0-9]{2,3}", size) or max(map(int, size.split("x"))) > 4096:
    raise SystemExit("Use SIZE=WIDTHxHEIGHT with each dimension between 100 and 4096")
if output.suffix.lower() != ".png":
    raise SystemExit("OUT must end in .png")
ready = threading.Event()


class Handler(SimpleHTTPRequestHandler):
    def __init__(self, *args):
        super().__init__(*args, directory=str(web))

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path == "/capture-ready":
            ready.set()
            self.send_response(204)
            self.end_headers()
        else:
            super().do_GET()


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    web = root / "web"
    shutil.copytree("frontend/static", web)
    shutil.copyfile("frontend/testdata/history-browser.js", web / "fixture.js")
    index = web / "index.html"
    index.write_text(index.read_text().replace("<head>", '<head><script src="/fixture.js"></script>', 1))
    image = root / "screen.png"
    args = [os.environ["AGEUI_TEST_CHROME"], "--headless", "--no-first-run",
            "--disable-background-networking", "--disable-dev-shm-usage",
            "--force-prefers-reduced-motion", "--virtual-time-budget=5000",
            f"--user-data-dir={root / 'profile'}", f"--screenshot={image}",
            "--window-size=" + size.replace("x", ",")]
    if os.getenv("AGEUI_TEST_CHROME_NO_SANDBOX") == "1":
        args.append("--no-sandbox")
    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        url = f"http://127.0.0.1:{server.server_port}/?capture={view}&lang={locale}&test={view}"
        try:
            result = subprocess.run(args + [url], capture_output=True, timeout=30)
        finally:
            server.shutdown()
    if result.returncode or not ready.is_set() or not image.is_file():
        raise SystemExit(f"Could not capture {view}. " + result.stderr.decode(errors="replace")[-500:])
    output.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(image, output)
    print(output)
