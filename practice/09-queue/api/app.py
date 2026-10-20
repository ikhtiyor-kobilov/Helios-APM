import json
import os
import uuid

import pika
from flask import Flask, jsonify, request

app = Flask(__name__)
QUEUE = "emails"


def publish(message):
    # shortcut: har so'rovda yangi ulanish — o'quv uchun yetarli, yuk ostida pool kerak.
    conn = pika.BlockingConnection(pika.URLParameters(os.environ["AMQP_URL"]))
    try:
        ch = conn.channel()
        ch.queue_declare(queue=QUEUE, durable=True)
        ch.basic_publish(exchange="", routing_key=QUEUE, body=json.dumps(message))
    finally:
        conn.close()


@app.post("/signup")
def signup():
    email = (request.get_json(silent=True) or {}).get("email")
    if not email:
        return jsonify(error="email kerak"), 400
    user_id = str(uuid.uuid4())
    publish({"user_id": user_id, "email": email, "template": "welcome"})
    return jsonify(user_id=user_id, queued=True), 202


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8000)
