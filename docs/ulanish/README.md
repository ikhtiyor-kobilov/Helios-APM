# Ilovani HELIOS'ga ulash

HELIOS — OpenTelemetry-native. Ya'ni ulash uchun HELIOS'ning maxsus agenti yoki
SDK'si yo'q: ilovangizga standart OpenTelemetry SDK'sini qo'yasiz va uni
HELIOS'ning OTLP portiga yo'naltirasiz. Kod HELIOS haqida hech narsa bilmaydi.

Har bir til uchun alohida qo'llanma:

| Til | Fayl | Kodga tegiladimi |
|---|---|---|
| Go | [go.md](go.md) | ha — tracer provider qo'lda ulanadi |
| Node.js | [node.md](node.md) | yo'q — avtomatik instrumentatsiya |
| Python | [python.md](python.md) | yo'q — `opentelemetry-instrument` |
| Java | [java.md](java.md) | yo'q — `-javaagent` |
| .NET | [dotnet.md](dotnet.md) | yo'q — CLR profiler |
| PHP | [php.md](php.md) | yo'q — PECL kengaytmasi |
| Ruby | [ruby.md](ruby.md) | bitta initializer fayli |
| Rust | [rust.md](rust.md) | ha — `tracing` qatlami qo'lda |
| Collector / Compose / Kubernetes | [collector.md](collector.md) | yo'q |
| PostgreSQL'ning o'z metrikalari | [postgresql.md](postgresql.md) | yo'q — Collector receiver |
| Docker konteynerlari va host | [docker.md](docker.md) | yo'q — Collector receiver |

Quyidagi 4 qadam hamma tilga birdek tegishli. Til faylini ochishdan oldin
shularni bajaring.

---

## 1-qadam. Endpoint'ni aniqlang

Collector ikkita portni ochadi (`.env` dagi `HELIOS_OTLP_*_HOST_PORT`):

| Protokol | Port | `OTEL_EXPORTER_OTLP_ENDPOINT` qiymati |
|---|---|---|
| HTTP/protobuf va HTTP/JSON | `4318` | `http://HELIOS-HOST:4318` |
| gRPC | `4317` | `http://HELIOS-HOST:4317` |

Standart tanlov — **HTTP/protobuf**: u proxy va load balancer'lardan gRPC
o'tmagan joyda ham o'tadi.

Endpoint'ga `/v1/traces` qo'shmang. SDK yo'lni o'zi qo'shadi:
`/v1/traces`, `/v1/logs`, `/v1/metrics`. Yo'lni faqat
`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` kabi signalga xos o'zgaruvchi ishlatsangiz
yozasiz.

`HELIOS-HOST` qayerdan ko'rinishiga e'tibor bering:

- ilova host'da ishlasa — `localhost`;
- ilova boshqa konteynerda, HELIOS bilan bir Compose tarmog'ida bo'lsa —
  `http://collector:4318` (compose servis nomi, `localhost` emas: konteyner
  ichida `localhost` o'sha konteynerning o'zi);
- ilova boshqa host'da bo'lsa — HELIOS host'ining IP/DNS nomi, va 4318-port
  firewall'dan ochilgan bo'lishi kerak.

## 2-qadam. API kalit (agar kerak bo'lsa)

`.env` da standart holat:

```
HELIOS_INGEST_REQUIRE_KEY=false
```

Bu holda ingest kalitsiz qabul qilinadi — laboratoriya uchun qulay, ochiq
tarmoq uchun emas. Kalitni majburiy qilsangiz (`true`), har bir eksport shu
ikki sarlavhadan birini olib kelishi kerak:

```
Authorization: Bearer <kalit>
X-Helios-Api-Key: <kalit>
```

SDK'da bu bitta o'zgaruvchi:

```bash
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
```

Kalitni olish yo'llari:

1. **Konsol** — `http://HELIOS-HOST:8081/setup`. Sehrgar servis nomini so'raydi,
   faqat shu servisga tegishli `ingest` scope'li kalit yaratadi, servisni
   reyestrga oldindan yozadi va sizning instance'ingiz endpoint'i qo'yilgan
   tayyor snippet'ni beradi. Kalit matni **bir marta** ko'rsatiladi.
2. **API**:

```bash
curl -XPOST http://HELIOS-HOST:8080/api/v1/setup/keys \
  -H "Content-Type: application/json" \
  -H "Cookie: <sessiya>" \
  -d '{"service":"checkout","target":"python"}'
```

   Javobdagi `key_shown_once` — yagona marta qaytariladigan ochiq matn.

Kalit kodga yozilmaydi. Hamma qo'llanmada u muhit o'zgaruvchisi orqali
beriladi: endpoint yoki kalit o'zgarsa, qayta deploy qilish shart bo'lmaydi va
kalit repozitoriyga tushmaydi.

## 3-qadam. Servisni nomlang

Konsolda ko'rinadigan hamma narsa — xarita, SLO, qoidalar, RCA — shu ikki
atributga bog'lanadi:

```bash
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="deployment.environment=production,service.version=v2.4.1"
```

- `service.name` — majburiy. Bu nom bo'yicha servis reyestrda o'zi paydo
  bo'ladi, birinchi flush'dayoq.
- `deployment.environment` — yozilmasa `production` deb hisoblanadi.
- `service.version` — ixtiyoriy, lekin **change intelligence** shu bilan
  ishlaydi: regressiya qaysi reliz bilan kelganini u ko'rsatadi.

Nomni bir marta tanlang. Keyin o'zgartirsangiz, HELIOS uni yangi servis deb
biladi va eski nom tarixi alohida qoladi.

### `peer.service` — bazani nima deb chaqirish kerak

Baza, kesh va brokerlar o'zi telemetriya yubormaydi: xaritada ular faqat
ularga qilingan chaqiruvlar orqali paydo bo'ladi. Nomi ham shundan olinadi —
`peer.service` bo'lsa o'sha, bo'lmasa `db.system`. Ya'ni qo'ymasangiz, butun
estate'dagi har bir PostgreSQL bitta `postgresql` degan tugunga yopishadi:
bitta doira, bitta latency, aslida bir-biriga aloqasi yo'q bazalar uchun.

```bash
# Java agent, .NET, Node — hammasida bitta o'zgaruvchi:
export OTEL_INSTRUMENTATION_COMMON_PEER_SERVICE_MAPPING="10.0.3.11=orders-db,redis-prod.internal=cart-cache"
```

Mapping kalitlari — `net.peer.name` qiymatlari (host yoki IP). SDK mapping'ni
qo'llab-quvvatlamasa, span'ga `peer.service` atributini o'zingiz qo'ying.

## 4-qadam. Tekshiring

Birinchidan, quvur ishlayotganini kodsiz sinang — bitta OTLP/JSON span:

```bash
curl -XPOST http://HELIOS-HOST:4318/v1/traces \
  -H 'Content-Type: application/json' \
  -d '{"resourceSpans":[{"resource":{"attributes":[
        {"key":"service.name","value":{"stringValue":"smoke-test"}}]},
      "scopeSpans":[{"spans":[{
        "traceId":"5b8efff798038103d269b633813fc60c",
        "spanId":"eee19b7ec3c1b174",
        "name":"salom-helios","kind":1,
        "startTimeUnixNano":"'$(date +%s)000000000'",
        "endTimeUnixNano":"'$(date +%s)000000000'"}]}]}]}'
```

`200` qaytsa quvur ochiq. Kalit majburiy bo'lsa `-H "Authorization: Bearer
<kalit>"` qo'shing; `401` — kalit rad etildi, `400` — tana o'qilmadi.

Ikkinchidan, ilovani ishga tushirgach:

- konsolda `http://HELIOS-HOST:8081/setup` — jonli panel holatni aytadi:
  `connected`, `key_rejected`, `payload_rejected`, `wrong_service`;
- yoki API: `GET /api/v1/setup/status?service=checkout`;
- yoki servislar ro'yxati: `GET /api/v1/services`.

Servis birinchi marta ko'ringanda HELIOS unga avtomatik bitta SLO va uchta
qoida beradi — hech narsa sozlamasangiz ham u kuzatuv ostida bo'ladi.

---

## Uchta signal

Traces har doim yoqilgan. Qolgan ikkitasi `.env` da boshqariladi:

```
HELIOS_LOGS_ENABLED=true
HELIOS_METRICS_ENABLED=true
```

`false` bo'lsa collector o'sha endpoint'ni umuman ochmaydi — SDK `404` oladi.

**Loglar.** OTLP log yozuvi ichida `trace_id` va `span_id` bo'lsa, HELIOS logni
trace bilan bog'laydi va so'rov sahifasidan uning loglariga o'tish mumkin
bo'ladi. Buning uchun ilovada log framework'iga OTel ko'prigi ulanishi kerak —
har bir til faylida ko'rsatilgan. `severity_text` ("error", "warn", …) yuborsangiz
raqamli darajaga o'giriladi va filtrlar ishlaydi.

**Metrikalar.** Gauge, Sum (delta va cumulative) va Histogram to'liq saqlanadi.
Summary va exponential histogram alohida tur sifatida saqlanmaydi.

**Profillar.** Profillar OTLP orqali emas, pprof fayli sifatida yuboriladi:

```bash
curl -XPOST "http://HELIOS-HOST:8080/api/v1/ingest/profiles?service=checkout&env=production&type=cpu&version=v2.4.1" \
  -H "Authorization: Bearer <kalit>" \
  --data-binary @cpu.pprof
```

`type` majburiy ravishda siz aytasiz (`cpu`, `heap`, `goroutine`, `block`,
`mutex`) — pprof fayl nimani o'lchaganini yozadi, lekin nima maqsadda
olinganini yozmaydi.

## Deploy'larni xabar qilish

RCA "sababi — deploy" degan xulosani faqat deploy haqida bilsa chiqara oladi.
CI quvuringizga bitta so'rov qo'shing:

```bash
curl -XPOST http://HELIOS-HOST:8080/api/v1/ingest/changes \
  -H 'Content-Type: application/json' \
  -H "Authorization: Bearer <kalit>" \
  -d '{"service":"checkout","kind":"deploy","env":"production",
       "version":"v2.4.1","previous_version":"v2.4.0",
       "title":"Tiered pricing","author":"release-bot","source":"github-actions",
       "commit_sha":"a1b2c3d4"}'
```

Noma'lum maydon jimgina tashlanmaydi, xato qaytadi: deploy job'i nazoratsiz
ishlaydi, xato birinchi ishga tushishda ko'rinishi kerak.

## Tez-tez uchraydigan xatolar

| Alomat | Sabab |
|---|---|
| `404` eksportda | Endpoint'ga `/v1/traces` qo'lda qo'shilgan, SDK ikkinchi marta qo'shgan; yoki logs/metrics `.env` da o'chirilgan |
| `401` | Kalit majburiy, sarlavha yo'q yoki noto'g'ri |
| `429` | Kalitning `quota_rps` / `quota_bytes_per_minute` chegarasi; `Retry-After` qaytadi |
| Servis ko'rinmaydi | `service.name` yo'q, yoki servis retire qilingan (`?include_retired=1` bilan tekshiring) |
| Har bir servis o'z trace'ining ildizi | Propagator ulanmagan — servislararo kontekst uzatilmayapti |
| Konteynerdan `connection refused` | `localhost` ishlatilgan; konteyner ichida `localhost` — o'sha konteyner |
| Jarayon tugaganda oxirgi span'lar yo'q | Batch eksporter flush qilmagan; shutdown chaqirilmagan |
