# Bazalar, brokerlar va tashqi API'lar xaritada

Ilovangiz chaqiradigan har bir tizim (baza, kesh, broker, tashqi API) SIRIUS
xaritasida alohida tugun bo'lib chiqadi. Buning uchun o'sha tizimga hech narsa
o'rnatilmaydi: SIRIUS uni **ilovaning o'z span'laridan** ko'radi. OpenTelemetry
SDK har bir chaqiruvga standart atributlar qo'yadi, SIRIUS shularni o'qiydi.
Shuning uchun texnologiya muhim emas — MySQL, MongoDB, Redis, Kafka,
RabbitMQ, NATS, SQS, gRPC, S3 yoki istalgan HTTP API bir xil yo'l bilan
ko'rinadi.

| Ilova span'idagi atribut | Xaritada nima bo'ladi |
|---|---|
| `db.system` (`mysql`, `mongodb`, `redis`…) | baza yoki kesh tuguni |
| `messaging.system` (`kafka`, `rabbitmq`, `nats`…) | broker tuguni |
| `rpc.system` + `rpc.service` | gRPC yoki AWS servisi tuguni |
| HTTP chaqiruv + `server.address` (yoki `url.full`) | tashqi API tuguni |

## Tugun nomi qanday tanlanadi

1. `peer.service`, agar SDK'da qo'yilgan bo'lsa — eng aniq nom.
2. Baza va brokerlarda — `server.address` (masalan `shop-db`). Bitta
   texnologiyadagi ikki xil server ikki xil tugun bo'ladi.
3. U ham bo'lmasa — texnologiya nomi (`postgresql`, `kafka`).
4. HTTP'da — host nomi (`api.partner.com`). Lekin faqat hech qachon
   instrumentlangan servis javob bermagan host uchun. Agar host ortida
   SIRIUS'ga ulangan servis bo'lsa, u o'z nomi bilan chiqadi va ikkinchi
   tugun paydo bo'lmaydi.

Bir server turli manzillar bilan chaqirilsa (`shop-db` va
`shop-db.internal`), xaritada ikkita tugun chiqadi. Buni oldini olish uchun
chaqiruvchi servisda `peer.service` qo'ying, masalan
`OTEL_INSTRUMENTATION_COMMON_PEER_SERVICE_MAPPING=shop-db.internal=shop-db`
(Java agent'i).

## Tugun ustiga bosilganda

Xaritada baza, broker yoki tashqi API tanlanganda yon panelda quyidagilar
chiqadi:

- chaqiruvlar soni, xatolar va javob vaqti grafigi;
- **kim chaqiradi** — har bir servisning ulushi;
- **undan nima so'raladi** — SQL'lar (literal'lar `?` bilan yig'ilgan),
  Redis buyruqlari, `publish`/`process` operatsiyalari. Har biri bilan birga
  baza yoki topic/queue nomi, yuborgan servislar, o'rtacha vaqt va p95
  ko'rsatiladi. "Eng sekin (p95)" tugmasi ro'yxatni eng sekin so'rov bo'yicha
  saralaydi;
- PostgreSQL uchun qo'shimcha — wait state'lar va `EXPLAIN` planlari
  ([postgresql.md](postgresql.md), 4-bo'lim).

Broker'da consumer tomoni ham ko'rinadi: topic'ni o'qiydigan servis
`process` qatorida turadi.

## Tizimning o'z metrikalari

Span'lar tizimni chaqiruvchi tomondan ko'rsatadi. Tizimning ichki holati —
consumer lag, queue chuqurligi, ulanishlar soni — OpenTelemetry Collector
(contrib) receiver'laridan keladi. Hammasi bir xil ulanadi:

```yaml
receivers:
  kafkametrics:              # yoki rabbitmq, mysql, mongodb, redis, elasticsearch…
    brokers: [kafka:9092]
    scrapers: [brokers, topics, consumers]

processors:
  resource:
    attributes:
      - key: service.name
        value: kafka           # xaritadagi tugun nomi bilan BIR XIL
        action: upsert
  batch: {}

exporters:
  otlphttp:
    endpoint: http://<sirius-host>:4318

service:
  pipelines:
    metrics:
      receivers: [kafkametrics]
      processors: [resource, batch]
      exporters: [otlphttp]
```

| Tizim | Receiver | Asosiy metrika |
|---|---|---|
| Kafka | `kafkametrics` | `kafka.consumer_group.lag` |
| RabbitMQ | `rabbitmq` | `rabbitmq.message.current` (queue chuqurligi) |
| MySQL | `mysql` | `mysql.threads`, `mysql.buffer_pool.usage` |
| MongoDB | `mongodb` | `mongodb.connection.count`, `mongodb.operation.time` |
| Redis | `redis` | `redis.clients.connected`, `redis.memory.used` |
| Elasticsearch | `elasticsearch` | `elasticsearch.cluster.health` |

SIRIUS ularni o'sha tugun nomi bilan saqlaydi: `/api/v1/metrics/query` orqali
o'qiladi, PostgreSQL ulanishlari esa RCA'da saturation sifatida hisobga
olinadi. Xaritadagi yon panel bu metrikalarni hozircha chizmaydi. Har bir
receiver'ning to'liq sozlamalari uning contrib'dagi README'sida.
