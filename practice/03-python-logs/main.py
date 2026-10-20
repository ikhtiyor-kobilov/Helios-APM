import logging
import random
import time

from fastapi import FastAPI, HTTPException
from pydantic import BaseModel

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
log = logging.getLogger("auth")

app = FastAPI()
USERS = {"ali": "1234", "vali": "qwerty"}


class Login(BaseModel):
    username: str
    password: str


@app.post("/login")
def login(body: Login):
    log.info("login urinishi user=%s", body.username)
    if body.username not in USERS:
        log.warning("noma'lum foydalanuvchi user=%s", body.username)
        raise HTTPException(401, "noto'g'ri login")
    if USERS[body.username] != body.password:
        log.warning("noto'g'ri parol user=%s", body.username)
        raise HTTPException(401, "noto'g'ri login")
    log.info("muvaffaqiyatli kirish user=%s", body.username)
    return {"token": f"tok-{body.username}-{int(time.time())}"}


@app.get("/profile/{username}")
def profile(username: str):
    if random.random() < 0.1:
        log.error("profil bazasi javob bermadi user=%s", username)
        raise HTTPException(503, "vaqtincha ishlamayapti")
    return {"username": username, "plan": random.choice(["free", "pro"])}


@app.get("/health")
def health():
    return {"ok": True}
