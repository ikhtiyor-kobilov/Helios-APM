import random
import time

from flask import Flask, jsonify

app = Flask(__name__)


@app.get("/")
def index():
    return jsonify(message="salom, HELIOS")


@app.get("/users/<int:user_id>")
def user(user_id):
    if user_id > 100:
        return jsonify(error="topilmadi"), 404
    return jsonify(id=user_id, name=f"user-{user_id}")


@app.get("/slow")
def slow():
    time.sleep(random.uniform(0.5, 2.0))
    return jsonify(status="sekin, lekin ishladi")


@app.get("/error")
def error():
    raise RuntimeError("ataylab qilingan xato")


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000)
