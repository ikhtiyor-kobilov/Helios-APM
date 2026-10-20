"""Send N spans to an OTLP/HTTP endpoint as JSON, BATCH per request, with ids
unique to START (so a drill can count exactly what it sent). Used by
scripts/failure-drill.sh.
usage: otlp-load.py URL SERVICE N BATCH DELAY_S START"""
import json, sys, time, urllib.request, os
url, service, n, batch, delay, start = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4]), float(sys.argv[5]), int(sys.argv[6])
now = time.time_ns()
sent = failed = 0
i = start
while i < start + n:
    spans = []
    for j in range(batch):
        k = i + j
        spans.append({"traceId": "%032x" % (0xd1 << 120 | k), "spanId": "%016x" % (k + 1), "name": "GET /drill",
                      "kind": 2, "startTimeUnixNano": str(now), "endTimeUnixNano": str(now + 1_000_000),
                      "status": {"code": 2 if k % 10 == 0 else 1}})
    body = json.dumps({"resourceSpans": [{"resource": {"attributes": [{"key": "service.name", "value": {"stringValue": service}}]},
                                          "scopeSpans": [{"spans": spans}]}]}).encode()
    req = urllib.request.Request(url + "/v1/traces", data=body, headers={"Content-Type": "application/json"})
    for attempt in range(20):
        try:
            urllib.request.urlopen(req, timeout=10).read()
            sent += batch
            break
        except Exception as e:
            failed += 1
            time.sleep(0.5)
    i += batch
    time.sleep(delay)
print(f"sent={sent} retries={failed}")
