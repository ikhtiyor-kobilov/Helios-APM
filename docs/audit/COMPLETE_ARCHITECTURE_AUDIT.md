# Arxitektura auditi

Toʻliq tavsif [../tizim.md](../tizim.md) da. Bu yerda faqat chegaralar, egalik va xulosa bor.

## Xizmatlar va masʼuliyat

| Xizmat | Vazifasi | Nimaga yozadi |
|---|---|---|
| `sirius-collector` | OTLP qabul, WAL, tail sampling, service graph | ClickHouse, oʻz WAL volumeʼi |
| `sirius serve` | REST/SSE API, alert evaluator, tergov workeri, deploy xulosasi, sintetik tekshiruvlar | PostgreSQL; ClickHouseʼda oʻchirish va kam yozuvlar |
| `sirius migrate` | Ikkala baza sxemasi, bir martalik | ClickHouse, PostgreSQL |
| `sirius-console` | nginx: SPA va `/api/` proxy | hech narsaga |

Bu modulli monolit: bitta Go modul (test boʻlmagan ~67 ming qator, test ~46 ming qator),
ikkita binar. Mikroservisga boʻlish uchun oʻlchangan sabab yoʻq.

## Maʼlumot oqimi

```
SDK --OTLP--> ingress --> ring buffer --> batcher --> ClickHouse --> API --> konsol
                 |  toʻlsa                    | yozib boʻlmasa
                 +--------> WAL <-------------+
PostgreSQL: foydalanuvchi, qoida, alert holati, incident, tergov, sintetik natija, audit
```

Hodisa oqimi: qoida → `alert_states` → incident (bitta alert — bitta ochiq incident, unique
index) → tergov (worker, advisory lock) → xabar navbati va kvitansiyasi (`notification_deliveries`).

## Baza egaligi

| Maʼlumot | Egasi | Boshqa kim oʻqiydi |
|---|---|---|
| `spans`, `logs`, `metrics`, `*_1m`, `*_1h`, `transactions_*`, `service_edges_*` | collector | API |
| PostgreSQL jadvallari | API | collector oʻqiydi: kalitlar, kvota, xato qoidalari; yozadi: xizmatlar roʻyxati va yangi xizmatning standart qoidalari |
| Sxema | `sirius migrate` | — |

## Bogʻliqliklar

Go tomonda 10 ta bevosita modul (ClickHouse va PostgreSQL drayverlari, gRPC, protobuf, OTLP proto,
OpAMP, pprof, yaml, crypto), konsolda 7 ta runtime paket. Kafka, Redis yoki tashqi AI xizmati yoʻq.

## Xulosa

- Paket chegaralari toza: `causal`, `playbook`, `analysis` va `model` bazaga murojaat qilmaydi,
  shuning uchun jadvalli testlar bilan sinaladi.
- Dublikat RCA yoki dublikat worker topilmadi. `/api/v1/rca` (grafik boʻylab qidirish) va
  `internal/investigate` (incident tergovi) turli savolga javob beradi, lekin ikkalasi ham ball
  beradi: farqi [ROOT_CAUSE_ENGINE_ASSESSMENT.md](ROOT_CAUSE_ENGINE_ASSESSMENT.md) da.
- Yagona ClickHouse va yagona PostgreSQL — bitta nosozlik nuqtasi (O5).
- Migratsiyalar faqat oldinga yuradi. Orqaga qaytish yoʻli — eski image va backup; 044 kabi faqat
  ustun qoʻshadigan migratsiyada eski binar ham ishlayveradi.
