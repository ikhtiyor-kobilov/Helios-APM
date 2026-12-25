#!/usr/bin/env python3
"""End-to-end check of the console in a real browser.

Drives Chromium over the DevTools protocol (Playwright's browser download, no
Playwright package) against a running SIRIUS:

  1. an anonymous visit to a protected page lands on /login
  2. the login form signs in
  3. every main page renders: no error state, no uncaught exception, no 5xx
  4. a trace opens from the trace list (skipped when there are no traces)
  5. an incident opens and links to its evidence (skipped when there are none)
  6. with --write: an incident is declared, acknowledged and resolved through
     the API and seen resolved in the console. It stays in incident history,
     so run --write only against a throwaway stack (make failure-drill style).
  7. sign out from the account menu, and the session is gone server-side

  E2E_EMAIL=... E2E_PASSWORD=... python3 scripts/e2e.py [--base URL] [--write]

Exit status is the number of failed steps. Needs python3 websocket-client.
"""

import argparse
import glob
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request

import websocket

PAGES = [
    "/applications", "/services", "/map", "/transactions", "/errors",
    "/traces", "/logs", "/databases", "/infrastructure", "/resources",
    "/dashboards", "/events", "/alerts", "/incidents", "/changes",
    "/setup", "/account", "/admin/channels", "/admin/system",
]


def find_chrome():
    if os.environ.get("CHROME"):
        return os.environ["CHROME"]
    # The headless shell starts here; the full chrome of the same download hangs.
    for pattern in ("chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell",
                    "chromium-*/chrome-linux64/chrome"):
        found = sorted(glob.glob(os.path.expanduser("~/.cache/ms-playwright/" + pattern)))
        if found:
            return found[-1]
    for name in ("chromium", "chromium-browser", "google-chrome"):
        if shutil.which(name):
            return shutil.which(name)
    sys.exit("no Chromium found: set CHROME")


class Browser:
    def __init__(self, chrome, port=9333):
        self.profile = tempfile.mkdtemp(prefix="sirius-e2e-")
        args = [chrome, f"--remote-debugging-port={port}", "--remote-allow-origins=*",
                "--no-sandbox", "--use-gl=angle", "--use-angle=swiftshader",
                "--enable-unsafe-swiftshader", f"--user-data-dir={self.profile}",
                "--window-size=1440,900"]
        if "headless-shell" not in chrome:
            args.append("--headless=new")
        self.proc = subprocess.Popen(args + ["about:blank"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        deadline = time.time() + 60
        while True:
            try:
                pages = json.load(urllib.request.urlopen(f"http://127.0.0.1:{port}/json/list", timeout=2))
                page = next(p for p in pages if p.get("type") == "page")
                break
            except Exception:
                if time.time() > deadline:
                    self.close()
                    sys.exit("Chromium did not start")
                time.sleep(0.5)
        self.ws = websocket.create_connection(page["webSocketDebuggerUrl"], suppress_origin=True, timeout=30)
        self.next_id = 0
        self.exceptions, self.server_errors = [], []
        for domain in ("Page", "Runtime", "Network"):
            self.send(f"{domain}.enable")
        self.send("Network.setCacheDisabled", cacheDisabled=True)

    def send(self, method, **params):
        self.next_id += 1
        self.ws.send(json.dumps({"id": self.next_id, "method": method, "params": params}))
        while True:
            msg = json.loads(self.ws.recv())
            if msg.get("id") == self.next_id:
                if "error" in msg:
                    raise RuntimeError(f"{method}: {msg['error']}")
                return msg.get("result", {})
            self._event(msg)

    def _event(self, msg):
        method = msg.get("method")
        if method == "Runtime.exceptionThrown":
            self.exceptions.append(msg["params"]["exceptionDetails"].get("exception", {}).get("description", "exception"))
        elif method == "Network.responseReceived":
            resp = msg["params"]["response"]
            if resp["status"] >= 500 and "/api/" in resp["url"]:
                self.server_errors.append(f"{resp['status']} {resp['url']}")

    def eval(self, expr):
        result = self.send("Runtime.evaluate", expression=expr, awaitPromise=True, returnByValue=True)
        if "exceptionDetails" in result:
            raise RuntimeError(result["exceptionDetails"].get("text", "evaluate failed"))
        return result["result"].get("value")

    def wait(self, expr, timeout=20):
        deadline = time.time() + timeout
        while time.time() < deadline:
            if self.eval(expr):
                return True
            time.sleep(0.25)
        return False

    def goto(self, url):
        self.send("Page.navigate", url=url)
        self.wait("document.readyState === 'complete'")

    def close(self):
        try:
            self.proc.terminate()
            self.proc.wait(10)
        except Exception:
            self.proc.kill()
        shutil.rmtree(self.profile, ignore_errors=True)


# A page has settled when the shell is drawn and nothing is still loading.
SETTLED = ("!!document.querySelector('main') && !document.querySelector('.spinner, [aria-busy=\"true\"]')")
ERROR_STATE = "document.querySelector('.state-error') ? document.querySelector('.state-error').innerText : ''"

# The CSRF token is the readable cookie; the session cookie rides along itself.
API = """(async (method, path, body) => {
  const csrf = (document.cookie.match(/(?:^|; )sirius_csrf=([^;]+)/) || [])[1] || '';
  const r = await fetch(path, {method, credentials: 'include',
    headers: {'Content-Type': 'application/json', 'X-Sirius-CSRF': decodeURIComponent(csrf)},
    body: body ? JSON.stringify(body) : undefined});
  return {status: r.status, body: await r.text()};
})"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default=os.environ.get("E2E_BASE", "http://127.0.0.1:8081"))
    ap.add_argument("--write", action="store_true")
    opts = ap.parse_args()
    email, password = os.environ.get("E2E_EMAIL"), os.environ.get("E2E_PASSWORD")
    if not email or not password:
        sys.exit("set E2E_EMAIL and E2E_PASSWORD")
    base = opts.base.rstrip("/")
    failed = 0

    def report(name, ok, detail=""):
        nonlocal failed
        failed += ok is False
        mark = {True: "PASS", False: "FAIL", None: "SKIP"}[ok]
        print(f"{mark}  {name}" + (f"  — {detail}" if detail else ""), flush=True)

    b = Browser(find_chrome())
    try:
        b.send("Page.addScriptToEvaluateOnNewDocument",
               source="try { localStorage.setItem('sirius.tour.seen', 'yes') } catch {}")

        b.goto(base + "/services")
        ok = b.wait("location.pathname === '/login' && !!document.querySelector('input[name=email]')")
        report("anonymous visit is sent to /login", ok, b.eval("location.pathname"))

        b.eval("""(() => {
          const set = (el, v) => {
            Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, v);
            el.dispatchEvent(new Event('input', {bubbles: true}));
          };
          set(document.querySelector('input[name=email]'), %s);
          set(document.querySelector('input[name=password]'), %s);
          document.querySelector('form button[type=submit]').click();
        })()""" % (json.dumps(email), json.dumps(password)))
        ok = b.wait("location.pathname !== '/login'", 30)
        report("login form signs in", ok, "" if ok else b.eval("document.body.innerText.slice(0, 200)"))
        if not ok:
            return failed

        for path in PAGES:
            b.exceptions.clear()
            b.server_errors.clear()
            b.goto(base + path)
            b.wait(SETTLED, 30)
            time.sleep(1)  # the side requests a page fires after its first paint
            problems = b.exceptions + b.server_errors
            err = b.eval(ERROR_STATE)
            if err:
                problems.append(err.strip().splitlines()[0])
            if b.eval("location.pathname") == "/login":
                problems.append("sent back to /login")
            report(f"page {path}", not problems, "; ".join(problems)[:300])

        b.goto(base + "/traces")
        b.wait(SETTLED, 30)
        # The page settles before its list has arrived, so the link is waited for.
        b.wait("!!document.querySelector('a[href^=\"/traces/\"]')", 15)
        # The attribute: the first link is the chart's, and an SVG link has no pathname.
        href = b.eval("(document.querySelector('a[href^=\"/traces/\"]')?.getAttribute('href') || '').split('?')[0]")
        if not href:
            report("trace opens from the trace list", None, "no traces in range")
        else:
            b.exceptions.clear()
            b.goto(base + href)
            ok = b.wait(SETTLED, 30) and not b.eval(ERROR_STATE) and not b.exceptions
            report("trace opens from the trace list", ok, href)

        listed = json.loads(b.eval(API + "('GET', '/api/v1/incidents?limit=1')")["body"] or "{}")
        incidents = listed.get("incidents") or listed.get("items") or (listed if isinstance(listed, list) else [])
        if not incidents:
            report("incident links to its evidence", None, "no incidents")
        else:
            b.goto(f"{base}/incidents/{incidents[0]['id']}")
            b.wait(SETTLED, 30)
            links = b.eval("[...document.querySelectorAll('main a[href]')].map(a => a.pathname)"
                           ".filter(p => /^\\/(traces|services|logs|metrics|map)/.test(p)).length")
            report("incident links to its evidence", links > 0 and not b.eval(ERROR_STATE), f"{links} evidence links")

        if opts.write:
            made = b.eval(API + "('POST', '/api/v1/incidents', {title: 'e2e: declared by scripts/e2e.py', severity: 'info'})")
            ok = made["status"] in (200, 201)
            report("incident is declared", ok, f"HTTP {made['status']}")
            if ok:
                incident = json.loads(made["body"])
                ident = incident.get("id") or incident.get("incident", {}).get("id")
                for status in ("acknowledged", "resolved"):
                    r = b.eval(API + f"('PATCH', '/api/v1/incidents/{ident}', {{status: '{status}'}})")
                    report(f"incident is {status}", r["status"] == 200, f"HTTP {r['status']}")
                b.goto(f"{base}/incidents/{ident}")
                b.wait(SETTLED, 30)
                text = b.eval("document.querySelector('main').innerText.toLowerCase()")
                report("console shows the incident resolved", "e2e: declared" in text and "resolved" in text)

        b.goto(base + "/services")
        b.wait(SETTLED, 30)
        b.eval("document.querySelector('.account-trigger').click()")
        b.wait("!!document.querySelector('.account-signout')", 5)
        b.eval("document.querySelector('.account-signout').click()")
        ok = b.wait("location.pathname === '/login'", 15)
        me = b.eval(API + "('GET', '/api/v1/auth/me')")["status"]
        report("sign out ends the session", ok and me == 401, f"/auth/me after sign out: HTTP {me}")
        b.goto(base + "/incidents")
        report("protected page after sign out goes to /login", b.wait("location.pathname === '/login'"))
    finally:
        b.close()
    return failed


if __name__ == "__main__":
    sys.exit(main())
