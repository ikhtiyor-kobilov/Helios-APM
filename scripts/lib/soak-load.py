"""Steady OTLP/HTTP traffic for a soak: RATE requests a second for SECONDS,
each request a trace of seven spans over three services and three log lines,
1% of them failing. Timestamps are the moment of sending, so the collector's
rollups, service graph and retention see what a live estate sends.

Every span id is unique to the run (PREFIX in its top byte), so the soak can
count exactly what was stored. Writes one JSON line to OUT, every minute and
when done, so a run that is killed still says what it had sent:
{"traces": .., "spans": .., "logs": .., "failed_requests": .., "late_ticks": .., "done": ..}

usage: soak-load.py URL PREFIX RATE SECONDS OUT"""
import json, os, sys, time, urllib.request

url, prefix, rate, seconds, out = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4]), sys.argv[5]
ROUTES = ["/api/orders", "/api/orders/{id}", "/api/cart", "/api/checkout", "/api/products",
          "/api/products/{id}", "/api/search", "/api/users/{id}", "/health", "/api/payments"]


def attr(key, value):
    if isinstance(value, int):
        return {"key": key, "value": {"intValue": str(value)}}
    return {"key": key, "value": {"stringValue": value}}


def span(trace, sid, parent, name, kind, start, dur, error, attrs):
    s = {"traceId": trace, "spanId": sid, "name": name, "kind": kind,
         "startTimeUnixNano": str(start), "endTimeUnixNano": str(start + dur),
         "attributes": attrs, "status": {"code": 2 if error else 1}}
    if parent:
        s["parentSpanId"] = parent
    return s


def resource(service, key, items, field):
    return {"resource": {"attributes": [attr("service.name", service), attr("deployment.environment", "soak"),
                                        attr("service.instance.id", service + "-1")]},
            field: [{"scope": {"name": "soak"}, key: items}]}


def post(path, body):
    req = urllib.request.Request(url + path, data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"})
    for _ in range(5):
        try:
            urllib.request.urlopen(req, timeout=15).read()
            return True
        except Exception:
            time.sleep(1)
    return False


def record(done):
    # Through a rename, so a reader never sees half a line.
    with open(out + ".tmp", "w") as f:
        f.write(json.dumps({"traces": traces, "spans": sent_spans, "logs": sent_logs,
                            "failed_requests": failed, "late_ticks": late, "done": done}) + "\n")
    os.replace(out + ".tmp", out)


counter = 0
sent_spans = sent_logs = traces = failed = late = 0
start_wall = time.time()
tick = 0
while tick < seconds:
    web, api, db, logs = [], [], [], []
    now = time.time_ns()
    for _ in range(rate):
        counter += 1
        n = prefix << 56 | counter << 3
        trace = "%032x" % (prefix << 120 | counter)
        ids = ["%016x" % (n + k) for k in range(7)]
        route = ROUTES[counter % len(ROUTES)]
        error = counter % 100 == 0
        user = "u%d" % (counter % 1000)
        web.append(span(trace, ids[0], None, "GET " + route, 2, now, 40_000_000, error,
                        [attr("http.request.method", "GET"), attr("http.route", route),
                         attr("http.response.status_code", 500 if error else 200), attr("enduser.id", user)]))
        web.append(span(trace, ids[1], ids[0], "GET", 3, now + 1_000_000, 35_000_000, error,
                        [attr("http.request.method", "GET"), attr("server.address", "soak-api")]))
        api.append(span(trace, ids[2], ids[1], "GET " + route, 2, now + 2_000_000, 32_000_000, error,
                        [attr("http.request.method", "GET"), attr("http.route", route),
                         attr("http.response.status_code", 500 if error else 200)]))
        api.append(span(trace, ids[3], ids[2], "SELECT orders", 3, now + 3_000_000, 12_000_000, error,
                        [attr("db.system", "postgresql"), attr("db.operation.name", "SELECT"),
                         attr("db.collection.name", "orders"), attr("server.address", "soak-db")]))
        api.append(span(trace, ids[4], ids[2], "GET", 3, now + 16_000_000, 2_000_000, False,
                        [attr("db.system", "redis"), attr("db.operation.name", "GET"), attr("server.address", "soak-cache")]))
        api.append(span(trace, ids[5], ids[2], "HTTP POST", 3, now + 19_000_000, 10_000_000, False,
                        [attr("http.request.method", "POST"), attr("server.address", "soak-worker")]))
        db.append(span(trace, ids[6], ids[5], "POST /jobs", 2, now + 20_000_000, 8_000_000, False,
                       [attr("http.request.method", "POST"), attr("http.route", "/jobs")]))
        for k, (sev, text) in enumerate([(9, "request started " + route), (9, "order loaded"),
                                         (17 if error else 9, "query failed: timeout" if error else "request done")]):
            logs.append({"timeUnixNano": str(now + k * 1_000_000), "severityNumber": sev,
                         "severityText": "ERROR" if sev >= 17 else "INFO", "body": {"stringValue": text},
                         "traceId": trace, "spanId": ids[2], "attributes": [attr("enduser.id", user)]})
    ok = post("/v1/traces", {"resourceSpans": [resource("soak-web", "spans", web, "scopeSpans"),
                                               resource("soak-api", "spans", api, "scopeSpans"),
                                               resource("soak-worker", "spans", db, "scopeSpans")]})
    if ok:
        sent_spans += len(web) + len(api) + len(db)
        traces += rate
    else:
        failed += 1
    if post("/v1/logs", {"resourceLogs": [resource("soak-api", "logRecords", logs, "scopeLogs")]}):
        sent_logs += len(logs)
    else:
        failed += 1
    tick += 1
    if tick % 60 == 0:
        record(False)
    wait = start_wall + tick - time.time()
    if wait > 0:
        time.sleep(wait)
    else:
        late += 1

record(True)
