# Node.js ilovani HELIOS'ga ulash

Node'da kodga tegmaysiz. `auto-instrumentations-node` ilova yuklanishidan oldin
ro'yxatdan o'tadi va HTTP, Express, Fastify, pg, mysql2, redis, mongodb, gRPC va
o'nlab boshqa kutubxonalarni o'zi o'raydi.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Paketlar

```bash
npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node
```

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

## 3. Ishga tushirish

```bash
node --import @opentelemetry/auto-instrumentations-node/register app.js
```

Buyruq qatorini o'zgartira olmasangiz (PM2, Docker `CMD`, systemd) — xuddi
shu narsa o'zgaruvchi orqali:

```bash
export NODE_OPTIONS="--import @opentelemetry/auto-instrumentations-node/register"
```

`--import` hook ilovadan **oldin** yuklanishi shart. `app.js` ichida
`require('...')` qilsangiz kech qolasiz: Express allaqachon yuklangan bo'ladi va
patch qo'yiladigan joy qolmaydi. Eski Node versiyalarida `--import` o'rniga
`--require @opentelemetry/auto-instrumentations-node/register`.

## 4. Loglar

```bash
export OTEL_LOGS_EXPORTER="otlp"
```

Winston va Pino uchun ko'prik paketlar mavjud va avtomatik instrumentatsiya
ular o'rnatilgan bo'lsa ularni o'zi ulaydi — natijada har bir log yozuviga
o'sha paytdagi trace_id va span_id qo'shiladi. `console.log` bunday ishlamaydi:
u OTLP'ga chiqmaydi, faqat stdout'ga yozadi.

## 5. Metrikalar

```bash
export OTEL_METRICS_EXPORTER="otlp"
export OTEL_METRIC_EXPORT_INTERVAL="15000"
```

HTTP so'rov davomiyligi, xatolar, event loop kechikishi — hammasi avtomatik
instrumentatsiyadan keladi.

## 6. Kerak bo'lmagan instrumentatsiyani o'chirish

Shovqin ko'p bo'lsa (masalan `fs`):

```bash
export OTEL_NODE_DISABLED_INSTRUMENTATIONS="fs,dns"
```

## 7. Qo'lda span qo'shish

Faqat biznes qadamlari uchun. Avtomatik qamrov qolgan hammasini beradi:

```js
import { trace } from '@opentelemetry/api'

const tracer = trace.getTracer('checkout')
await tracer.startActiveSpan('to\'lovni hisoblash', async (span) => {
  try { return await calculate() } finally { span.end() }
})
```

`span.end()` `finally` da: chaqirilmagan span eksport qilinmaydi va trace
tugamagan bo'lib qoladi.

## 8. Bazaga nom berish (`peer.service`)

Java agent'dagi `OTEL_INSTRUMENTATION_COMMON_PEER_SERVICE_MAPPING` Node'da
**ishlamaydi** — 2026-10-17 da `@opentelemetry/auto-instrumentations-node`
0.81.2 bilan tekshirildi. Bazaning xaritadagi nomini instrumentatsiya hook'i
bilan qo'yasiz. Buning uchun `register` o'rniga o'zingizning kichik faylingiz
yuklanadi:

```js
// otel.js — ishga tushirish: node --require ./otel.js server.js
const { NodeSDK } = require('@opentelemetry/sdk-node')
const { getNodeAutoInstrumentations } = require('@opentelemetry/auto-instrumentations-node')

new NodeSDK({
  // Manzil, servis nomi va resurs atributlari avvalgidek OTEL_* env'dan o'qiladi.
  instrumentations: [
    getNodeAutoInstrumentations({
      '@opentelemetry/instrumentation-pg': {
        requestHook: (span) => span.setAttribute('peer.service', 'orders-db'),
      },
      '@opentelemetry/instrumentation-redis': {
        responseHook: (span) => span.setAttribute('peer.service', 'cart-cache'),
      },
    }),
  ],
}).start()
```

Shundan keyin xaritada `postgresql` emas, `orders-db` tuguni chiqadi.

## Tuzoqlar

- ESM loyihada `--import`, CommonJS'da `--require`. Aralashtirsangiz hook
  jim turadi — xato ham bermaydi, span ham bermaydi.
- Lambda yoki qisqa umrli jarayonda batch eksporter flush ulgurmaydi;
  `SIGTERM` da `provider.shutdown()` chaqiring.
- `OTEL_SERVICE_NAME` yo'q bo'lsa, servis `unknown_service:node` nomi bilan
  keladi — konsolda shu nom ko'rinadi.
