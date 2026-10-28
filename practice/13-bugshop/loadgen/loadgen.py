"""loadgen — bugshop'ga doimiy, real foydalanuvchiga o'xshash trafik."""
import json
import os
import random
import threading
import time
import urllib.error
import urllib.request

TARGET = os.environ.get("TARGET", "http://gateway:8300")
RPS = float(os.environ.get("RPS", "3"))
WORKERS = 4


def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(TARGET + path, data=data, method=method, headers={"content-type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            r.read()
    except urllib.error.HTTPError:
        pass  # 4xx/5xx — kutilgan
    except Exception as e:
        print(f"loadgen: {method} {path}: {e}", flush=True)


def popular_product():
    return random.choice([1, 2, 3, 4, 5]) if random.random() < 0.6 else random.randint(1, 50)


def checkout():
    body = {"user": random.randint(1, 1000),
            "items": [{"product": popular_product(), "qty": random.randint(1, 3)} for _ in range(random.randint(1, 4))],
            "coupon": random.choices([None, "SAVE10", "SAVE20", "FREE"], [70, 15, 13, 2])[0]}
    if random.random() < 0.03:
        body = {"items": []}
    call("POST", "/api/checkout", body)


def orders():
    user = random.randint(1, 10) if random.random() < 0.15 else random.randint(11, 1000)
    if random.random() < 0.03:
        user = random.randint(5000, 9999)
    call("GET", f"/api/orders?user={user}")


def search():
    q = "a" * random.randint(22, 25) if random.random() < 0.08 else random.choice(["choy.", "non.", "guruch.", "olma"])
    call("GET", f"/api/search?q={q}")


ACTIONS = [
    (lambda: call("GET", "/api/products"), 35),
    (lambda: call("GET", f"/api/products/{popular_product()}"), 15),
    (orders, 20),
    (checkout, 20),
    (search, 6),
    (lambda: call("GET", "/api/report"), 2),
    (lambda: call("GET", "/api/coupons"), 2),
]


def worker():
    funcs, weights = zip(*ACTIONS)
    while True:
        random.choices(funcs, weights)[0]()
        time.sleep(random.expovariate(RPS / WORKERS))


if __name__ == "__main__":
    print(f"loadgen: {RPS} rps -> {TARGET}", flush=True)
    for _ in range(WORKERS):
        threading.Thread(target=worker, daemon=True).start()
    while True:
        time.sleep(3600)
