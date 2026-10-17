# Ilovani HELIOS'ga ulash

HELIOS — OpenTelemetry-native. Ya'ni ulash uchun HELIOS'ning maxsus agenti yoki
SDK'si yo'q: ilovangizga standart OpenTelemetry SDK'sini qo'yasiz va uni
HELIOS'ning OTLP portiga yo'naltirasiz. Kod HELIOS haqida hech narsa bilmaydi.

## 5 daqiqada: Docker Compose'dagi ilova

Ikki fayl o'zgaradi, uchinchi qadam bitta buyruq:

| Fayl | Nima qo'shiladi | Nima uchun |
|---|---|---|
| ilovaning `docker-compose.yml` | 4 ta `OTEL_*` o'zgaruvchi va HELIOS tarmog'i | telemetriya **qayerga** va **qaysi nom** bilan boradi |
| ilovaning `Dockerfile` | OpenTelemetry paketi va ishga tushirish buyrug'i | telemetriyani **kim** yig'adi |
| — | `deploy/agent` ni bir marta ishga tushirish | konteynerlarning CPU, xotira, throttling'i |

HELIOS shu host'da `make up` bilan ishlab turgan bo'lsin. Boshqa host'da bo'lsa,
pastdagi [1-qadam](#1-qadam-endpointni-aniqlang) ga qarang.

### A. `docker-compose.yml`

<table>
<tr><th>Oldin</th><th>Keyin</th></tr>
<tr><td>

```yaml
services:
  checkout:
    build: .
    ports: ["8000:8000"]
    environment:
      DATABASE_URL: postgres://db/orders
```

</td><td>

```yaml
services:
  checkout:
    build: .
    ports: ["8000:8000"]
    environment:
      DATABASE_URL: postgres://db/orders
      OTEL_SERVICE_NAME: checkout
      OTEL_RESOURCE_ATTRIBUTES: service.namespace=shop,deployment.environment=production,service.version=${APP_VERSION:-dev}
      OTEL_EXPORTER_OTLP_ENDPOINT: http://collector:4318
      OTEL_EXPORTER_OTLP_PROTOCOL: http/protobuf
    networks: [default, helios]

networks:
  helios:
    external: true
    name: helios_default
```

</td></tr>
</table>

- `collector` — HELIOS'ning collector servisi, `helios_default` esa uning
  tarmog'i (`COMPOSE_PROJECT_NAME=helios` bo'lganda). Ilova shu tarmoqqa
  qo'shilgani uchun HELIOS portlari host'da `127.0.0.1` da qolaveradi.
- `networks:` yozilsa Compose standart tarmoqni avtomatik qo'shmaydi, shuning
  uchun `default` qo'lda yoziladi — busiz `checkout` o'z bazasini ko'rmay qoladi.
- `OTEL_SERVICE_NAME` — konsoldagi servis nomi. Keyin o'zgartirsangiz, HELIOS uni
  yangi servis deb biladi.
- Ingest kaliti majburiy bo'lsa (`HELIOS_INGEST_REQUIRE_KEY=true`), yana bitta
  qator: `OTEL_EXPORTER_OTLP_HEADERS: Authorization=Bearer ${HELIOS_API_KEY}`.

### B. `Dockerfile`

Bu to'rt tilda kodga tegilmaydi — o'zgarish faqat Dockerfile'da.

**Python**

<table>
<tr><th>Oldin</th><th>Keyin</th></tr>
<tr><td>

```dockerfile
FROM python:3.12-slim
WORKDIR /app
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . .
CMD ["gunicorn", "-b", "0.0.0.0:8000", "app:app"]
```

</td><td>

```dockerfile
FROM python:3.12-slim
WORKDIR /app
COPY requirements.txt .
RUN pip install -r requirements.txt \
 && pip install opentelemetry-distro opentelemetry-exporter-otlp \
 && opentelemetry-bootstrap -a install
COPY . .
CMD ["opentelemetry-instrument", \
     "gunicorn", "-b", "0.0.0.0:8000", "app:app"]
```

</td></tr>
</table>

`opentelemetry-bootstrap` o'rnatilgan kutubxonalarga (Flask, psycopg, redis…)
qarab ularning instrumentatsiyasini qo'yadi, shuning uchun u `requirements.txt`
dan **keyin** turadi. Batafsil: [python.md](python.md).

**Node.js**

<table>
<tr><th>Oldin</th><th>Keyin</th></tr>
<tr><td>

```dockerfile
FROM node:22-slim
WORKDIR /app
COPY package*.json ./
RUN npm ci --omit=dev
COPY . .
CMD ["node", "server.js"]
```

</td><td>

```dockerfile
FROM node:22-slim
WORKDIR /app
COPY package*.json ./
RUN npm ci --omit=dev \
 && npm install --no-save @opentelemetry/api \
      @opentelemetry/auto-instrumentations-node
COPY . .
ENV NODE_OPTIONS="--import @opentelemetry/auto-instrumentations-node/register"
CMD ["node", "server.js"]
```

</td></tr>
</table>

Paketlarni `package.json` ga qo'shsangiz, `npm install` qatori kerak emas.
Batafsil: [node.md](node.md).

**Java**

<table>
<tr><th>Oldin</th><th>Keyin</th></tr>
<tr><td>

```dockerfile
FROM eclipse-temurin:21-jre
COPY target/app.jar /app/app.jar
CMD ["java", "-jar", "/app/app.jar"]
```

</td><td>

```dockerfile
FROM eclipse-temurin:21-jre
COPY target/app.jar /app/app.jar
ADD --chmod=644 https://github.com/open-telemetry/opentelemetry-java-instrumentation/releases/latest/download/opentelemetry-javaagent.jar /otel/javaagent.jar
ENV JAVA_TOOL_OPTIONS="-javaagent:/otel/javaagent.jar"
CMD ["java", "-jar", "/app/app.jar"]
```

</td></tr>
</table>

`--chmod=644`: URL'dan `ADD` qilingan fayl `600` bo'lib tushadi va ilova root
bo'lmagan foydalanuvchi bilan ishlasa agentni o'qiy olmaydi. Batafsil:
[java.md](java.md).

**.NET**

<table>
<tr><th>Oldin</th><th>Keyin</th></tr>
<tr><td>

```dockerfile
FROM mcr.microsoft.com/dotnet/aspnet:8.0
WORKDIR /app
COPY publish/ .
ENTRYPOINT ["dotnet", "Checkout.dll"]
```

</td><td>

```dockerfile
FROM mcr.microsoft.com/dotnet/aspnet:8.0
WORKDIR /app
ENV OTEL_DOTNET_AUTO_HOME=/otel
RUN apt-get update \
 && apt-get install -y --no-install-recommends curl unzip \
 && curl -sSfL https://github.com/open-telemetry/opentelemetry-dotnet-instrumentation/releases/latest/download/otel-dotnet-auto-install.sh | sh \
 && rm -rf /var/lib/apt/lists/*
COPY publish/ .
ENTRYPOINT ["/bin/sh", "-c", \
  ". /otel/instrument.sh && exec dotnet Checkout.dll"]
```

</td></tr>
</table>

`instrument.sh` CLR profiler o'zgaruvchilarini qo'yadi; ular `dotnet` bilan
bitta jarayonda bo'lishi kerak, shuning uchun `exec`. Batafsil:
[dotnet.md](dotnet.md).

**Go, Rust, PHP, Ruby** — bu tillarda Dockerfile'ning o'zi yetmaydi (Go va
Rust'da tracer kodda ulanadi, PHP'da kengaytma, Ruby'da initializer fayl).
Compose qismi (A) o'zgarmaydi; qolgani: [go.md](go.md), [rust.md](rust.md),
[php.md](php.md), [ruby.md](ruby.md).

### C. Konteyner metrikalari — bir marta, har bir Docker host'da

Span'lar so'rov qancha kutganini ko'rsatadi; konteyner CPU limitiga urilgani
yoki xotirasi tugagani esa host agentidan keladi:

```bash
cd deploy/agent
cp .env.example .env    # DOCKER_GID: getent group docker | cut -d: -f3
docker compose up -d
```

Agent Docker socket'ini va host'ning `/proc` ini faqat o'qiydi, chorak yadrodan
ko'p olmaydi. Har bir konteyner metrikasi span'lardagi nom bilan tushadi
(`OTEL_SERVICE_NAME` → Compose servis nomi → konteyner nomi), HELIOS'ning o'z
konteynerlari (`io.helios.role=self` label'i) esa tashlanadi. Nima o'qilishi va
RCA'da nima bo'lishi: [docker.md](docker.md).

### D. Tekshirish

```bash
docker compose up -d --build
```

Bir-ikki so'rov yuboring va konsolda `http://HELIOS-HOST:8081/setup` ni oching —
`checkout` uchun `connected` ko'rinishi kerak. Ko'rinmasa, pastdagi
[xatolar jadvali](#tez-tez-uchraydigan-xatolar) ga qarang. Servis birinchi
span'idayoq xaritada paydo bo'ladi va avtomatik bitta SLO va uchta qoida oladi.

---

## Batafsil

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
| Docker konteynerlari va host | [docker.md](docker.md) | yo'q — tayyor agent: `deploy/agent` |

Quyidagi 4 qadam hamma tilga birdek tegishli — Compose'siz (systemd, VM,
boshqa host) ulayotganda til faylini ochishdan oldin shularni bajaring.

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
- ilova shu host'dagi konteynerda bo'lsa — `http://collector:4318`, konteyner
  `helios_default` tarmog'iga qo'shilgan holda (yuqoridagi A-qadam).
  `localhost` emas: konteyner ichida `localhost` o'sha konteynerning o'zi;
- ilova boshqa host'da bo'lsa — HELIOS host'ining IP/DNS nomi. HELIOS'ning
  `.env` ida `HELIOS_BIND_IP=0.0.0.0` bo'lishi (standart `127.0.0.1` portni
  faqat shu host'ga ochadi) va 4318-port firewall'dan ochilgan bo'lishi kerak.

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

Konsolda ko'rinadigan hamma narsa — xarita, SLO, qoidalar, RCA — shu
atributlarga bog'lanadi:

```bash
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

- `service.name` — majburiy. Bu nom bo'yicha servis reyestrda o'zi paydo
  bo'ladi, birinchi flush'dayoq.
- `service.namespace` — servis qaysi **ilovaga** (application) tegishli. Konsol
  ilova tanlashdan boshlanadi: xarita, servislar, trace'lar, loglar va alertlar
  tanlangan ilova doirasida ko'rinadi. Bu atributsiz servis hech qaysi ilovaga
  tushmaydi — "Biriktirilmagan" ro'yxatida qoladi va uning xaritasi alohida
  chizilmaydi. Bitta mahsulotning hamma servisiga bir xil qiymat bering
  (`shop`), konsolda keyin qo'lda ham o'zgartirsa bo'ladi.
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
# Java agent'da bitta o'zgaruvchi:
export OTEL_INSTRUMENTATION_COMMON_PEER_SERVICE_MAPPING="10.0.3.11=orders-db,redis-prod.internal=cart-cache"
```

Mapping kalitlari — `net.peer.name` qiymatlari (host yoki IP). SDK mapping'ni
qo'llab-quvvatlamasa, span'ga `peer.service` atributini o'zingiz qo'ying.

Node'da bu o'zgaruvchi ishlamaydi (2026-10-17, `@opentelemetry/auto-instrumentations-node`
0.81.2 bilan tekshirildi: span'larda `peer.service` paydo bo'lmadi). Node'da
`instrumentation-pg` / `instrumentation-redis` `requestHook` orqali span'ga
`peer.service` qo'yiladi — [node.md](node.md).

Ilova tanlangan xaritada `peer.service` siz baza ham o'qiladigan nom oladi:
`postgresql · orders` (ilova chaqirgan `db.name` lar). Lekin bir ilova bitta
motorning bir nechta bazasiga ulansa, ular baribir bitta tugun bo'ladi —
ajratish yo'li faqat `peer.service`.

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

Deploy'dan 15 daqiqa o'tib HELIOS uni o'zi baholaydi: yangi build eskisi bilan
(`version`/`previous_version` va `service.version` atributi bo'yicha), versiya
yuborilmasa — deploy'dan keyingi daqiqalar oldingi yarim soat bilan
solishtiriladi. Natija Changes sahifasida deploy yonida ko'rinadi; yomonlashgan
bo'lsa `HELIOS_DEPLOY_CHANNELS` dagi kanallarga xabar boradi.

### Deploy'dan oldin: error budget darvozasi

Deploy job'idan oldin bitta qadam — servisning error budget'i deploy'ga ruxsat
beradimi:

```yaml
deploy-gate:
  stage: deploy
  script:
    - HELIOS_URL=https://HELIOS-HOST HELIOS_TOKEN=$HELIOS_TOKEN
      scripts/deploy-gate.sh checkout production
```

Javob `allow`, `warn` yoki `block`. Budget tugagan yoki kritik tezlikda
yonayotgan bo'lsa — `block` (exit 1). Rollback har doim o'tadi. Shoshilinch
holatda `HELIOS_GATE_OVERRIDE="sabab"` bilan blokdan o'tiladi, sabab job
log'ida qoladi. HELIOS javob bermasa darvoza ochiq qoladi
(`HELIOS_GATE_FAIL_CLOSED=1` buni teskari qiladi).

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
