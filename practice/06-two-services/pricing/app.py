import os
import random
import time

from flask import Flask, jsonify

app = Flask(__name__)
DELAY_MS = int(os.environ.get("DELAY_MS", "0"))
ERROR_RATE = float(os.environ.get("ERROR_RATE", "0"))


@app.get("/price/<int:product_id>")
def price(product_id):
    time.sleep((DELAY_MS + random.randint(5, 40)) / 1000)
    if random.random() < ERROR_RATE:
        return jsonify(error="narx xizmati ishlamadi"), 500
    return jsonify(product=product_id, amount=product_id * 1500, currency="UZS")


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000)
