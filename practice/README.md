# HELIOS amaliyoti — 0 dan advanced gacha

12 ta oddiy, Docker'ga o'ralgan ilova. **Hech biri HELIOS'ga ulanmagan** —
ulashni o'zingiz qilasiz, qadamma-qadam chatda o'rganamiz.
Yordamchi hujjat: `/opt/SRE/helios/docs/ulanish/`.

| # | Lab | Nima o'rganiladi | Til / komponent | Port |
|---|---|---|---|---|
| 01 | python-hello | birinchi servis, trace, xato | Python Flask | 8101 |
| 02 | node-hello | ikkinchi til, POST, 4xx/5xx | Node Express | 8102 |
| 03 | python-logs | loglar, darajalar, trace↔log bog'lash | Python FastAPI | 8103 |
| 04 | node-postgres | baza, sekin SQL, SQL xato | Node + PostgreSQL | 8104 |
| 05 | python-redis | kesh hit/miss, tashqi bog'liqlik | Python + Redis | 8105 |
| 06 | two-services | distributed tracing, servis xaritasi | Node → Python | 8106 |
| 07 | go-postgres | qo'lda instrumentatsiya (agent yo'q) | Go + PostgreSQL | 8107 |
| 08 | java-spring | Java agent, N+1 so'rov | Spring Boot + PostgreSQL | 8108 |
| 09 | queue | asinxron trace, producer/consumer | Python → RabbitMQ → Node | 8109 |
| 10 | chaos | SLO, alert, incident, OOM | Python | 8110 |
| 11 | canary | release'lar, versiya solishtirish | Node ×2 + nginx | 8111 |
| 12 | shop | hammasi birga (capstone) | Node, Python, Go, PG, Redis, RabbitMQ | 8112 |
| 13 | bugshop | 16 ta yashirin nosozlikni faqat HELIOS orqali topish | Node, Python, Go, PG, Redis | 8300 |

Har labda `loadgen` bor — o'zi to'xtovsiz so'rov yuborib turadi.

```bash
cd /opt/practice/01-python-hello
docker compose up -d --build     # ishga tushirish
docker compose logs -f           # loglar
docker compose down -v           # to'xtatish va tozalash
```

Qoida: bir vaqtda bitta lab ishlasin (host og'ir). Lab tugagach — `down -v`,
keyin konsolda servisni nafaqaga chiqarish / tozalash.

## Har lab uchun vazifa

- **01** — `hello` HELIOS'da `deployment.environment=practice` bilan ko'rinsin.
  `/error` xato klassi, `/slow` sekin trace, `/users/150` 404 — qaysi biri xato hisoblanadi?
- **02** — `shop` ni ulang. 400/404 bilan 500 ning HELIOS'dagi farqi nima?
- **03** — `auth` loglari HELIOS Logs'da ko'rinsin va har log o'z trace'iga bog'lansin.
  Noto'g'ri parol urinishlarini loglardan qanday topasiz?
- **04** — xaritada `notes → postgresql`. `/report` sekinligi kodda yoki SQL'da? `/broken` xatosi qayerda ko'rinadi?
  Qo'shimcha: PostgreSQL'ning o'z metrikalari.
- **05** — kesh tozalanganda (har ~60 s) latency qanday o'zgaradi? Redis xaritada bormi?
- **06** — bitta `checkout` trace'i ikkala servisdan o'tsin. Keyin:
  `PRICING_DELAY_MS=700 docker compose up -d pricing` — HELIOS aybdorni to'g'ri ko'rsatdimi?
  `PRICING_ERROR_RATE=0.3` bilan ham.
- **07** — Go'da avtomatik agent yo'q. SDK'ni kodga o'zingiz qo'shasiz: HTTP server, `database/sql`.
  409 (mablag' yetmadi) xatomi yoki biznes natijami?
- **08** — Java agent bilan ulang (kodga tegmasdan). `/books/report` dagi N+1 ni trace'dan toping.
- **09** — `signup` → RabbitMQ → `mailer` bitta trace bo'lsinmi? Yo'qolgan xatlar (`nack`) qayerda ko'rinadi?
- **10** — `fragile` uchun SLO va alert yarating, keyin sindiring:
  ```bash
  curl -XPOST localhost:8110/chaos -H 'Content-Type: application/json' -d '{"error_rate":0.3}'
  curl -XPOST localhost:8110/chaos -H 'Content-Type: application/json' -d '{"latency_ms":900}'
  curl -XPOST localhost:8110/chaos -H 'Content-Type: application/json' -d '{"leak_mb_per_req":2}'
  curl localhost:8110/cpu
  curl -XPOST localhost:8110/chaos/reset
  ```
  Har biridan keyin: alert keldimi, incident ochildimi, root cause to'g'rimi?
- **11** — avval ikkala instance `1.0.0`. Keyin canary chiqaring:
  `CANARY_VERSION=2.0.0 docker compose up -d fx-canary`. Releases'da v2 yomonligi ko'rindimi?
  `service.version` qayerdan keladi?
- **12** — 5 ta servis, 3 ta til, 3 ta infra. Xaritada hamma chiziq bo'lsin; bitta buyurtma
  trace'i gateway → orders → catalog/payments → postgres → rabbitmq → notifier.
  Keyin `PAYMENTS_ERROR_RATE=0.2` va `docker compose stop redis` — HELIOS nima deydi?

## Servisni chiqarish (har lab oxirida)

1. `docker compose down -v`
2. Konsol: **Admin → Xizmatlar** → servis → **Nafaqaga chiqarish** (qaytariladi).
3. **Tozalash** — telemetriya butunlay o'chadi, **qaytarib bo'lmaydi**.
