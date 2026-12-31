"""Drive the real UI over a private Chromium DevTools pipe, with no test routes."""
import itertools
import json
import os
import signal
import subprocess
import sys
import tempfile
import time

mode, job = sys.argv[1:]
assert mode in ("live", "history") and job.isdecimal()
signal.alarm(80)
serial = itertools.count(1)
pending = bytearray()


def call(method, params=None, session=None):
    command = dict(id=next(serial), method=method, params=params or {})
    if session:
        command["sessionId"] = session
    writer.write(json.dumps(command).encode() + b"\0")
    writer.flush()
    while True:
        while 0 not in pending:
            part = os.read(rx, 65536)
            if not part:
                raise RuntimeError("Chromium exited")
            pending.extend(part)
        boundary = pending.index(0)
        reply = json.loads(pending[:boundary])
        del pending[:boundary+1]
        if reply.get("id") == command["id"]:
            if "error" in reply:
                raise RuntimeError(method + " failed")
            return reply["result"]


def evaluate(js):
    response = call("Runtime.evaluate", {"expression": js, "returnByValue": True}, tab)
    if "exceptionDetails" in response:
        raise RuntimeError("UI action failed")
    return response["result"].get("value")


def wait(label, condition):
    for _ in range(220):
        if evaluate("Boolean(" + condition + ")"):
            print("verified", label, flush=True)
            return
        time.sleep(0.2)
    print("job rows", evaluate("document.querySelector('#jobs')?.innerText?.slice(0,200)"))
    print("history rows", evaluate("document.querySelector('#history-rows')?.innerText?.slice(0,200)"))
    raise RuntimeError("timeout at " + label + " on " + evaluate("location.pathname"))


def click(selector):
    node = "document.querySelector(" + json.dumps(selector) + ")"
    wait(selector, node + " && !" + node + ".disabled")
    evaluate(node + ".click()")


def check():
    call("Page.navigate", {"url": "http://frontend:8080/login"}, tab)
    wait("login", "document.readyState==='complete' && document.querySelector('#username')")
    evaluate("document.querySelector('#username').value='tester';"
             "document.querySelector('#password').value='fixture-password';"
             "document.querySelector('.login-form').requestSubmit()")
    wait("signed-in application", "document.readyState==='complete' && "
         "document.querySelector('#current-user')?.textContent==='tester'")
    click('[aria-controls="my-jobs-view"]')
    if mode == "history":
        wait("history view", "!document.querySelector('#job-history').hidden || "
             "(document.querySelector('#show-job-history').click(), false)")
    rows = "#jobs" if mode == "live" else "#history-rows"
    row = ("Array.from(document.querySelectorAll('" + rows + " tr')).find(r => "
           "r.textContent.includes('ageui-e2e') && r.cells[0]?.querySelector('.job-cell-value')?"
           ".textContent==='" + job + "')")
    wait("job " + job, row)
    evaluate(row + ".querySelector('.job-details-trigger').click()")
    wait("job details", "document.querySelector('#job-details[open]')?.textContent.includes('ageui-e2e')")
    evaluate("document.querySelector('#job-details').close()")
    if mode == "live":
        click('[data-open-panel="administration"]')
        click("#admin-users")
        click('.user-row[data-user="tester"]')
        wait("tester card with one held job",
             "document.querySelector('#user-details[open] #user-details-heading')?.textContent==='tester'"
             " && document.querySelectorAll('.activity-metrics dd')[2]?.textContent==='1'")


with tempfile.TemporaryDirectory() as profile:
    child_rx, tx = os.pipe()
    rx, child_tx = os.pipe()
    browser = subprocess.Popen([
        "bash", "-c", f"exec chromium 3<&{child_rx} 4>&{child_tx} "
        "--remote-debugging-pipe --headless --no-sandbox --no-first-run --disable-gpu "
        "--disable-background-networking --no-proxy-server --user-data-dir=" + profile,
    ], pass_fds=(child_rx, child_tx), stderr=subprocess.DEVNULL)
    os.close(child_rx)
    os.close(child_tx)
    try:
        with os.fdopen(tx, "wb") as writer:
            target = call("Target.createTarget", {"url": "about:blank"})
            tab = call("Target.attachToTarget", dict(target, flatten=True))["sessionId"]
            check()
    finally:
        browser.terminate()
        browser.wait(timeout=6)
