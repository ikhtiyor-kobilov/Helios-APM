# Javoblar (spoiler!)

| # | Muammo | Qayerda | HELIOS'da qanday ko'rinadi |
|---|---|---|---|
| 1 | Redis kalit turi to'qnashuvi: checkout `product:{id}` ni string qiladi, `/products/{id}` uni hash deb o'qiydi → `WRONGTYPE` | orders `product()` + `checkout()` | `/api/products/{id}` 500, mashhur mahsulotlarda (1–5) ko'proq; xato klassi `redis.exceptions.ResponseError` |
| 2 | `FREE` kupon → `ZeroDivisionError` | orders `checkout()` | checkout 500, stack trace |
| 3 | Ulanish sizishi: #2 xatosida DB ulanishi `_inflight` da qoladi ("idle in transaction"). ~40–60 daqiqada `max_connections=40` to'ladi → orders'ning barcha DB endpointlari `too many clients` | orders `checkout()` | DB ulanishlar soni asta o'sadi, keyin keskin xatolar to'lqini |
| 4 | N+1 so'rov: har buyurtma va har mahsulot uchun alohida SELECT | orders `orders()` | bitta trace'da yuzlab bir xil SQL span |
| 5 | Indeks yo'q: `order_items(order_id)`, `orders(user_id)` → seq scan | postgres schema | DB statement sekin, VIP mijozlar (1–10) uchun `/api/orders` 5 s dan oshib 504 |
| 6 | Gateway 5 s timeout → VIP so'rovlari 504, lekin orders ishni davom ettiraveradi | gateway `forward()` | gateway'da 504, orders'da 200 lekin uzun span |
| 7 | Bank uzilishi: har 15 daqiqada 2 daqiqa payments 3 s kutib 504 qaytaradi; orders 2 s timeout → 503 | payments `charge()` | checkout xatolari soat sayin 4 marta, davriy naqsh; edge orders→payments qizaradi |
| 8 | Payments tail latency: 5% so'rov +2 s → orders timeout'ga tushadi | payments | p99 baland, p50 normal |
| 9 | Tasodifiy 3% `ledger write failed` 500 va limitdan oshgan summa 402 | payments | xato darajasi fon; 402 biznes xatosi |
| 10 | Qulf kutish: stock UPDATE dan keyin to'lov shu tranzaksiya ichida kutiladi → mashhur mahsulotlarda row lock | orders `checkout()` | DB lock wait, checkout latency mahsulotga bog'liq |
| 11 | ReDoS: `/^([a-z0-9]+)+\.$/` uzun `aaaa…` da eksponensial → Node event loop bloklanadi, **barcha** gateway so'rovlari sekinlashadi | gateway `search()` | gateway CPU sakrashi, bir vaqtda hamma endpoint latency |
| 12 | Xotira sizishi: `recent` massivi har so'rovda 16 KB qo'shadi → ~1 soatda 256 MB limit → OOM kill, restart | gateway | konteyner xotirasi chiziqli o'sadi, keyin restart |
| 13 | Goroutine sizishi: audit kanalini hech kim o'qimaydi | payments `charge()` | goroutine soni monoton o'sadi |
| 14 | Sekin hisobot: `lower(note) like '%gift%'` + 3 jadval join, indeks ishlamaydi | orders `report()` | `/api/report` ~1 s, eng og'ir SQL |
| 15 | Mavjud bo'lmagan endpoint `/api/coupons` (404), noma'lum user (404), bo'sh body (400) | loadgen trafik | 4xx shovqini — 5xx dan ajratishni o'rganish |
| 16 | `RELEASE=v2` katalog keshini o'chiradi → `/api/products` har safar DB'ga boradi | orders `products()` | reliz oldi/keyin solishtirish: latency va DB so'rovlar soni oshadi |
