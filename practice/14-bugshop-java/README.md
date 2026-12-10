# bugshop-java — HELIOS bilan amaliyot uchun nosoz do'kon (Java)

`13-bugshop` ning Java'dagi akasi. Uchta Spring Boot servis, OpenTelemetry Java agent
bilan (kodda OTel yo'q, agent `-javaagent` orqali ulanadi).

Ishingiz tugagach: `docker compose down -v`.

## Tuzilishi

```
loadgen (Python, ~3 rps) → storefront (Spring Boot, :8400) ──→ partner (tashqi hamkor servisi)
                                 │
                                 ▼
                           order-api (Spring Boot, JPA/HikariCP) ── shop-db (Postgres 16)
                                 │                           └── shop-cache (Redis 7)
                                 ▼  topic "orders"
                           shop-broker (Redpanda, Kafka protokoli)
                                 │
                                 ▼
                           fulfilment (Spring Kafka consumer) ── shop-db
```

| Endpoint | Nima qiladi |
|---|---|
| `GET /api/products` | katalog (Redis kesh) |
| `GET /api/products/{id}` | bitta mahsulot |
| `GET /api/orders?user={id}` | mijoz buyurtmalari (mahsulot nomlari bilan) |
| `POST /api/checkout` | `{"user":5,"items":[{"product":2,"qty":1}],"coupon":"SAVE10"}` → buyurtma va `orders` topic'iga xabar |
| `GET /api/report` | "gift" savdo hisoboti |
| `GET /api/recommendations?user={id}` | hamkor servisidan tavsiyalar |

`fulfilment` har buyurtma xabarini o'qib, `shipments` jadvaliga yozadi.

## Boshqarish

HELIOS lokal stack'i (`helios_default` tarmog'i, `collector:4318`) ishlab turishi kerak.

```bash
cd practice/14-bugshop-java
docker compose up -d --build        # ishga tushirish (birinchi build ~5-10 daqiqa, JVM'lar ~3 daqiqada ko'tariladi)
docker compose logs -f orders       # loglar
docker compose stop loadgen         # trafikni to'xtatish
docker compose down -v              # hammasini o'chirish (ma'lumot ham)
```

"Reliz" qilish: `docker-compose.yml` da `orders` → `RELEASE: v2` va
`service.version=2.0.0`, keyin `docker compose up -d orders`.

Resurs: jami ~2.5 GB RAM, ~2.5 CPU (har konteynerda limit bor).

## Vazifa

Ilovada **10 dan ortiq** turli muammo bor: xatolar, sekinlik, resurs sizishi, JVM
muammolari, navbat (Kafka) muammolari, tashqi servis, noto'g'ri reliz. Ba'zilari darhol,
ba'zilari bir necha daqiqa yoki soatdan keyin ko'rinadi. Kodni o'qimasdan, faqat HELIOS
orqali toping: qaysi servis, qaysi endpoint, qaysi SQL/kod qatori, qachondan beri,
sababi nima.

Javoblar: `SOLUTIONS.md` (avval o'zingiz toping!).
