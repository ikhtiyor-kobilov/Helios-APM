import json
import os
import random
import time

import redis
from flask import Flask, jsonify

app = Flask(__name__)
cache = redis.Redis.from_url(os.environ["REDIS_URL"])
TTL = int(os.environ.get("CACHE_TTL", "30"))


def load_from_slow_source(product_id):
    # Sekin "tashqi tizim" — kesh bo'lmasa har so'rov shu yerda kutadi.
    time.sleep(random.uniform(0.3, 0.9))
    return {"id": product_id, "name": f"mahsulot-{product_id}", "price": product_id * 1000}


@app.get("/products/<int:product_id>")
def product(product_id):
    key = f"product:{product_id}"
    cached = cache.get(key)
    if cached:
        return jsonify(source="cache", **json.loads(cached))
    data = load_from_slow_source(product_id)
    cache.setex(key, TTL, json.dumps(data))
    return jsonify(source="origin", **data)


@app.post("/cache/flush")
def flush():
    cache.flushdb()
    return jsonify(flushed=True)


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000)
