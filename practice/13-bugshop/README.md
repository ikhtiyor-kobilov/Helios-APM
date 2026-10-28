# bugshop — HELIOS bilan amaliyot uchun nosoz do'kon

Ishingiz tugagach: `docker compose down -v`.

## Tuzilishi

```
loadgen (Python, ~3 rps) → gateway (Node 22, :8300) → orders (Python Flask/gunicorn) → payments (Go)
                                                         ├─ postgres 16
                                                         └─ redis 7
```

| Endpoint | Nima qiladi |
|---|---|
| `GET /api/products` | katalog (redis kesh) |
| `GET /api/products/{id}` | bitta mahsulot |
| `GET /api/orders?user={id}` | mijoz buyurtmalari |
| `POST /api/checkout` | `{"user":5,"items":[{"product":2,"qty":1}],"coupon":"SAVE10"}` |
| `GET /api/report` | "gift" savdo hisoboti |
| `GET /api/search?q=...` | mahsulot kodini tekshirish |

## Boshqarish

```bash
cd practice/13-bugshop
docker compose up -d            # ishga tushirish
docker compose logs -f orders   # loglar
docker compose stop loadgen     # trafikni to'xtatish
docker compose down -v          # hammasini o'chirish (ma'lumot ham)
```

"Reliz" qilish: `docker-compose.yml` da `orders` → `RELEASE: v2`, keyin `docker compose up -d orders`.

## Vazifa

Ilovada **10 dan ortiq** turli muammo bor: xatolar, sekinlik, resurs sizishi,
tashqi servis uzilishlari, noto'g'ri reliz. Kodni o'qimasdan, faqat HELIOS orqali
toping: qaysi servis, qaysi endpoint, qaysi SQL/kod qatori, qachondan beri, sababi nima.

Javoblar: `SOLUTIONS.md` (avval o'zingiz toping!).
