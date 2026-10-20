import json
import os
import random
import time

import redis
from flask import Flask, jsonify

app = Flask(__name__)
r = redis.Redis.from_url(os.environ["REDIS_URL"], decode_responses=True)

PRODUCTS = {i: {"id": i, "name": f"mahsulot-{i}", "price": 5000 * i} for i in range(1, 21)}


@app.before_request
def seed_stock():
    # Birinchi so'rovda omborni to'ldiradi; keyin no-op.
    if r.setnx("stock:seeded", 1):
        for pid in PRODUCTS:
            r.set(f"stock:{pid}", 50)


@app.get("/products")
def products():
    cached = r.get("products:all")
    if cached:
        return app.response_class(cached, mimetype="application/json")
    time.sleep(random.uniform(0.1, 0.3))
    body = json.dumps(list(PRODUCTS.values()))
    r.setex("products:all", 20, body)
    return app.response_class(body, mimetype="application/json")


@app.get("/products/<int:pid>")
def product(pid):
    if pid not in PRODUCTS:
        return jsonify(error="topilmadi"), 404
    return jsonify(PRODUCTS[pid], stock=int(r.get(f"stock:{pid}") or 0))


@app.post("/products/<int:pid>/reserve/<int:qty>")
def reserve(pid, qty):
    left = r.decrby(f"stock:{pid}", qty)
    if left < 0:
        r.incrby(f"stock:{pid}", qty)
        return jsonify(error="omborda yetarli emas"), 409
    if left < 5:
        r.incrby(f"stock:{pid}", 50)  # yetkazib beruvchi kelib to'ldirdi
    return jsonify(reserved=qty, left=left)


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000, threaded=True)
