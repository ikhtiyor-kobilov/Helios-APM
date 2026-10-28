"""orders — katalog, buyurtmalar va checkout."""
import json
import logging
import os
import uuid

import psycopg
import redis
import requests
from flask import Flask, jsonify, request

DB = os.environ["DATABASE_URL"]
PAYMENTS = os.environ.get("PAYMENTS_URL", "http://payments:7000")
RELEASE = os.environ.get("RELEASE", "v1")
COUPONS = {"SAVE10": 10, "SAVE20": 5, "FREE": 0}  # qiymat: necha so'mdan 1 so'm chegirma

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s orders %(message)s")
log = logging.getLogger("orders")
app = Flask(__name__)
cache = redis.Redis.from_url(os.environ["REDIS_URL"], socket_timeout=1)
_inflight = {}  # tugallanmagan checkout tranzaksiyalari


def db(**kw):
    return psycopg.connect(DB, **kw)


@app.get("/health")
def health():
    return "ok"


@app.get("/products")
def products():
    if RELEASE == "v1":
        hit = cache.get("products")
        if hit:
            return app.response_class(hit, mimetype="application/json")
    with db() as c:
        rows = c.execute("select id, name, price, stock from products order by id").fetchall()
    body = json.dumps([{"id": r[0], "name": r[1], "price": float(r[2]), "stock": r[3]} for r in rows])
    cache.set("products", body, ex=30)
    return app.response_class(body, mimetype="application/json")


@app.get("/products/<int:pid>")
def product(pid):
    cached = cache.hgetall(f"product:{pid}")
    if cached:
        return jsonify({k.decode(): v.decode() for k, v in cached.items()})
    with db() as c:
        row = c.execute("select id, name, price, stock from products where id = %s", (pid,)).fetchone()
    if not row:
        return jsonify(error="product not found"), 404
    data = {"id": row[0], "name": row[1], "price": str(row[2]), "stock": row[3]}
    cache.hset(f"product:{pid}", mapping=data)
    cache.expire(f"product:{pid}", 60)
    return jsonify(data)


@app.get("/orders")
def orders():
    uid = request.args.get("user", type=int)
    if uid is None:
        return jsonify(error="user is required"), 400
    with db() as c:
        if not c.execute("select 1 from users where id = %s", (uid,)).fetchone():
            log.warning("orders for unknown user %s", uid)
            return jsonify(error="user not found"), 404
        out = []
        for oid, total, at in c.execute(
            "select id, total, created_at from orders where user_id = %s order by created_at desc", (uid,)
        ).fetchall():
            items = []
            for pid, qty in c.execute("select product_id, qty from order_items where order_id = %s", (oid,)).fetchall():
                name = c.execute("select name from products where id = %s", (pid,)).fetchone()[0]
                items.append({"product": name, "qty": qty})
            out.append({"id": oid, "total": float(total), "at": at.isoformat(), "items": items})
    return jsonify(out)


@app.post("/checkout")
def checkout():
    body = request.get_json(silent=True) or {}
    uid, items, coupon = body.get("user"), body.get("items"), body.get("coupon")
    if not isinstance(uid, int) or not items:
        return jsonify(error="user and items are required"), 400

    ref = uuid.uuid4().hex[:12]
    conn = db()
    _inflight[ref] = conn
    total = 0.0
    for it in items:
        row = conn.execute("select price from products where id = %s", (it["product"],)).fetchone()
        if row is None:
            conn.close()
            del _inflight[ref]
            return jsonify(error=f"product {it['product']} not found"), 404
        total += float(row[0]) * it["qty"]
    if coupon:
        total -= total / COUPONS[coupon]

    # zaxirani kamaytiramiz va to'lovni shu tranzaksiya ichida kutamiz
    for it in items:
        conn.execute("update products set stock = stock - %s where id = %s", (it["qty"], it["product"]))
        cache.set(f"product:{it['product']}", "dirty")
    try:
        r = requests.post(f"{PAYMENTS}/charge", json={"order_ref": ref, "amount": round(total, 2)}, timeout=2)
    except requests.RequestException as e:
        conn.rollback()
        conn.close()
        del _inflight[ref]
        log.error("payment call failed ref=%s: %s", ref, e)
        return jsonify(error="payment unavailable"), 503
    if r.status_code != 200:
        conn.rollback()
        conn.close()
        del _inflight[ref]
        log.error("payment rejected ref=%s status=%s body=%s", ref, r.status_code, r.text)
        return jsonify(error="payment failed"), 402 if r.status_code == 402 else 502

    oid = conn.execute(
        "insert into orders (user_id, total) values (%s, %s) returning id", (uid, round(total, 2))
    ).fetchone()[0]
    for it in items:
        conn.execute(
            "insert into order_items (order_id, product_id, qty) values (%s, %s, %s)", (oid, it["product"], it["qty"])
        )
    conn.commit()
    conn.close()
    del _inflight[ref]
    log.info("order %s placed user=%s total=%.2f", oid, uid, total)
    return jsonify(order=oid, total=round(total, 2)), 201


@app.get("/report")
def report():
    with db() as c:
        rows = c.execute(
            """select p.name, sum(oi.qty) as sold, count(distinct o.user_id) as buyers
               from order_items oi
               join orders o on o.id = oi.order_id
               join products p on p.id = oi.product_id
               where lower(oi.note) like '%gift%'
               group by p.name order by sold desc"""
        ).fetchall()
    return jsonify([{"product": r[0], "sold": r[1], "buyers": r[2]} for r in rows])
