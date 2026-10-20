import hashlib
import random
import threading
import time

from flask import Flask, jsonify, request

app = Flask(__name__)

# Nosozliklar ishlayotgan paytda /chaos orqali o'zgaradi — qayta deploy shart emas.
chaos = {"latency_ms": 0, "error_rate": 0.0, "leak_mb_per_req": 0}
_leak = []
_lock = threading.Lock()


@app.get("/work")
def work():
    with _lock:
        cfg = dict(chaos)
    time.sleep((cfg["latency_ms"] + random.randint(10, 60)) / 1000)
    if cfg["leak_mb_per_req"]:
        _leak.append(bytearray(cfg["leak_mb_per_req"] * 1024 * 1024))
    if random.random() < cfg["error_rate"]:
        return jsonify(error="chaos xatosi"), 500
    return jsonify(ok=True)


@app.get("/cpu")
def cpu():
    # ~1 soniya CPU yeyadi.
    end = time.time() + 1
    h = b"x"
    while time.time() < end:
        h = hashlib.sha256(h).digest()
    return jsonify(burned=True)


@app.get("/chaos")
def get_chaos():
    return jsonify(chaos, leaked_mb=sum(len(b) for b in _leak) // (1024 * 1024))


@app.post("/chaos")
def set_chaos():
    body = request.get_json(silent=True) or {}
    with _lock:
        for k in chaos:
            if k in body:
                chaos[k] = type(chaos[k])(body[k])
    return jsonify(chaos)


@app.post("/chaos/reset")
def reset():
    with _lock:
        chaos.update(latency_ms=0, error_rate=0.0, leak_mb_per_req=0)
    _leak.clear()
    return jsonify(chaos)


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000, threaded=True)
