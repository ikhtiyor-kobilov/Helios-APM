import os
import random
import time
import uuid

from flask import Flask, jsonify, request

app = Flask(__name__)
DELAY_MS = int(os.environ.get("DELAY_MS", "0"))
ERROR_RATE = float(os.environ.get("ERROR_RATE", "0"))


@app.post("/charge")
def charge():
    body = request.get_json(silent=True) or {}
    time.sleep((DELAY_MS + random.randint(50, 200)) / 1000)
    if random.random() < ERROR_RATE:
        return jsonify(error="bank shlyuzi ishlamadi"), 502
    if body.get("amount", 0) > 300000 and random.random() < 0.3:
        return jsonify(error="karta rad etildi"), 402
    return jsonify(payment_id=str(uuid.uuid4()), status="paid")


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000, threaded=True)
