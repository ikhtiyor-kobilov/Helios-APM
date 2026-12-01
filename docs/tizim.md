# HELIOS — tizim haqida to'liq hujjat

Holat: 2026-10-20, `main` (`4fdea8e`). Bu hujjat tizimning **nima qilishi va
qanday ishlashi** haqida. Endpointlarning to'liq parametrlari —
[`api.md`](api.md), ishga tushirish va sozlash — [`operations.md`](operations.md),
ilovani ulash — [`ulanish/`](ulanish/README.md).

---

## 1. HELIOS nima

HELIOS — o'zimizning serverda ishlaydigan, OpenTelemetry'ga asoslangan
**APM / observability** tizimi (Datadog, New Relic o'rnini bosadi).
U uchta signalni — **trace, log, metric** — qabul qiladi, saqlaydi, bir-biriga
bog'laydi va ustiga "**nima uchun buzildi**" degan savolga javob beradigan
tahlil qatlamini qo'yadi.

Uchta asosiy g'oya:

| G'oya | Ma'nosi |
|-------|---------|
| **Causal RCA** | Muammoning ildiz sababi ballar bilan saralab beriladi, har bir ball qaysi raqamlardan chiqqani ko'rinadi |
| **SLO-native** | Error budget va burn rate — asosiy tushuncha, plagin emas |
| **Change Intelligence** | Har bir yomonlashuv avtomatik ravishda unga sabab bo'lgan deploy yoki config o'zgarishiga bog'lanadi |

Muhim tamoyillar:

- **AI/ML yo'q.** LLM, ML model, embedding, vector store, RAG yo'q. Har bir
  tashxis deterministik: bir xil ma'lumot → bir xil javob, va har biri
  tushuntiriladi.
- **Soxta ma'lumot yo'q.** Demo, sintetik yoki statik ma'lumot ishlatilmaydi
  (2026-10-16 qoidasi); konsol faqat haqiqiy telemetriyani ko'rsatadi.
- **Konsol alohida servis.** `helios-console` image'i (nginx) SPA'ni beradi va
  `/api/`ni API'ga proxy qiladi; brauzer uchun bitta origin. Konsolni API'ga
  tegmasdan yangilash mumkin.

---

## 2. Arxitektura

```
sizning servislaringiz --OTLP--> helios-collector --> ClickHouse --> helios --> helios-console --> brauzer
                                 ring buffer + WAL    spans          REST/SSE   React SPA
                                 tail sampler         loglar         RCA
                                 service graph        metrikalar     SLO, alerting
                                 error rules          rollup'lar     incidentlar
                                                      PostgreSQL (boshqaruv ma'lumotlari)
```

| Komponent | Vazifasi |
|-----------|----------|
| `helios-collector` | OTLP qabul qiladi (HTTP `:4318`, gRPC `:4317`), WAL'ga yozadi, tail sampling, service graph, error rule'larni qo'llaydi, ClickHouse'ga yozadi. So'rov holatini saqlamaydi |
| `helios serve` | REST API (`:8080`), alert evaluator, investigation worker, deploy verdict, haftalik hisobot. Sxemani faqat u o'zgartiradi |
| `helios-console` | nginx: konsol SPA'si (`:8081`) va `/api/` → API proxy. O'z image'i (`web/console/Dockerfile`), root'siz, read-only |
| `helios migrate` | ClickHouse va PostgreSQL migratsiyalarini qo'llaydi (bir martalik konteyner) |
| `helios bootstrap` | Birinchi owner'ni yaratadi; `--reset-password` — parolni tiklash |
| **ClickHouse** | Telemetriya: span'lar, trace indeksi, loglar, metrikalar, daqiqalik va soatlik rollup'lar |
| **PostgreSQL** | Boshqaruv qismi: foydalanuvchilar, kalitlar, jamoalar, alert qoidalari, kanallar, SLO, incidentlar, o'zgarishlar, dashboardlar, audit |

Ma'lumot oqimi: SDK → collector (ring buffer → WAL → batch) → ClickHouse.
Yozish vaqtida materialized view'lar daqiqalik (`*_1m`) va soatlik (`*_1h`)
rollup'larni to'ldiradi; API uzun oynalarda butun soatlarni soatlik jadvaldan,
chetdagi daqiqalarni daqiqalik jadvaldan o'qiydi (hour tiers).

---

## 3. O'rnatish va ishga tushirish

```bash
git clone https://github.com/Helios-APM/helios.git && cd helios
docker compose up -d
```

Hammasi shu. `.env` gitda saqlanadi, compose uni o'zi o'qiydi. Kirish:
`http://<host>:8081`, `admin@helios.local` / `helios-change-me` —
**darhol o'zgartiring:** `docker compose exec api helios bootstrap --reset-password`.

| Port | Nima |
|------|------|
| `8081` | Konsol (`/api/` API'ga proxy qilinadi) |
| `8080` | Faqat API (curl, scrape uchun) |
| `4318` / `4317` | OTLP HTTP / gRPC |

`HELIOS_BIND_IP=127.0.0.1` — standart holatda faqat shu mashinadan ochiladi.
Tashqaridan ochish uchun `0.0.0.0` qiling (avval parollarni almashtiring).

Makefile qulayliklari: `make up`, `make traffic` (oxirgi 5 daqiqada nima
keldi), `make graph`, `make backup`, `make backup-verify FROM=<dir>`,
`make restore`, `make console-dev`, `make console-check`, `make bench`.

Production: cluster'da, faqat VPN orqali, https://apm.example.com (GitLab CI
quradi, deploy qo'lda). Fayllar: `deploy/cluster/` (`app.yml`, `data.yml`,
`agent.yml`, `deploy.sh`, `production.env`), gateway — `deploy/gateway`.
Helm chart — `deploy/helm` (hozircha Kubernetes ishlatilmaydi, Docker birinchi).

---

## 4. Ilovani ulash

1. Konsolda **Quick setup** (`/setup`): til yoki platformani tanlang
   (Go, Java, Python, Node, .NET, PHP, Ruby, Rust, Docker, Collector, PostgreSQL).
2. Tayyor snippet beriladi — unda shu instansiyaning endpoint'i va yangi
   **ingest kaliti** bor.
3. Panel birinchi span kelganini ko'rsatadi; kelmasa — uchta odatiy sababdan
   qaysi biri ekanini aytadi.

Atributlar:

- `service.name` — majburiy; `service.namespace` — **majburiy**, ilova
  (application) shu bo'yicha guruhlanadi.
- `service.version` — deploy verdict versiya bo'yicha solishtirishi uchun.
- `deployment.environment` — muhit (`env` filtri).
- `peer.service` — tashqi chaqiruvlarda (DB, kesh, API). Busiz har bir
  PostgreSQL xaritada bitta `postgresql` tugunga birlashadi.

Har bir til bo'yicha batafsil: [`ulanish/`](ulanish/README.md).

**Yangi servisga avtomatik himoya:** birinchi marta ko'ringan servisga
avtomatik ravishda bitta SLO va uchta alert qoidasi beriladi
(`internal/provision`, `provisioned_at` qayta berilishdan saqlaydi).

---

## 5. Konsol sahifalari

Konsol: React 19 + Vite, uch tilda (English, O'zbekcha, Русский), kunduzgi va
tungi mavzu (foydalanuvchi soatiga qarab yoki qo'lda Auto/Day/Night),
WebGL osmon foni, login sahifasida "warp tunnel" effekti.

Oyna (vaqt oralig'i), muhit, yangilanish intervali, solishtirish, tanlangan
tugun — hammasi URL'da. Ya'ni har qanday ko'rinishni **havola** orqali
ulashish mumkin. Grafikda sudrab tanlash butun konsolni shu oraliqqa
yaqinlashtiradi (Back qaytaradi).

### Asosiy

| Sahifa | Yo'l | Nima ko'rsatadi |
|--------|------|-----------------|
| Services | `/services` | Har bir so'rov baholanadi: normal, slow, very slow, stalled, failed, 5xx, 4xx, suspicious; baseline bilan grafik; xatolar ortidagi muammolar; servis bo'yicha RED |
| Service detail | `/services/:name` | Throughput, xato, latency; latency heatmap (sekin banddagi trace va atributlar); xato turlari; instansiyalar; operatsiyalar; qo'shnilar; RCA; release solishtirish; health, explain, playbook |
| Applications | `/applications`, `/applications/:name` | Servislar `service.namespace` bo'yicha guruhlangan; ichida flow map, request scorecard, grafiklar, biznes tranzaksiyalar, muammolar. Ilovasiz yozuvlar "general" deb belgilanadi |
| Service map | `/map` | WebGL flow map: chapdan o'ngga, chiziqda so'rovlar harakatlanadi (soni = throughput, tezligi = latency, qizil = xato). 120+ tugunda ilova va texnologiya bo'yicha guruhlanadi. Tugun → baholangan so'rovlar va "nega qizil"; chiziq → shu chaqiruvlar seriyasi. Alert va deploy belgilari tugunda |
| Transactions | `/transactions`, `/transactions/view` | Biznes tranzaksiyalar: vaqt qayerga ketadi (exclusive time), ochish kerak bo'lgan trace'lar, xaritada yo'li |
| Databases | `/databases` | DB vaqti statement bo'yicha; vaqt seriyasi; PostgreSQL query plan va wait state'lar |
| Backends | `/backends` | Biz ishlatmaydigan, lekin chaqiradigan hamma narsa (DB, kesh, broker, tashqi API) — kutish vaqti bo'yicha saralangan; kim chaqiradi, nima so'raydi |
| Infrastructure | `/infrastructure` | Host va konteyner metrikalari (cluster agent / Collector orqali) |
| Traces | `/traces`, `/traces/:traceId` | Trace ro'yxati va waterfall: har bir span vaqt va chuqurlikda, atributlari bilan |
| Logs | `/logs` | Log oqimi, hajm gistogrammasi, pattern'lar (million qator bir necha shaklga), live tail |
| Metrics | `/metrics` | Metrika tanlash, bitta grafik, istalgan atribut bo'yicha bo'lish |
| Dashboards | `/dashboards` | O'z panellaringiz: so'rovlar baho bo'yicha, RED, metrikalar, heatmap, error budget, log pattern, incidentlar |
| Events / Changes | `/events`, `/changes` | Deploy va config xronologiyasi, deploy verdict belgisi bilan |
| Alerts | `/alerts` | Nima yonyapti, yonganda muzlatilgan sabab, silence'lar |
| SLOs | `/slos` | Maqsadlar qolgan budget bo'yicha saralangan, burndown |
| Incidents | `/incidents`, `/incidents/:id` | Incident Center va bitta incident tergovi (6-bo'limga qarang) |
| Report | `/report` | Haftalik hisobot |
| Glossary, Guide | `/glossary`, `/guide` | Atamalar lug'ati va qo'llanma |

### Admin (`/admin/...`)

`users`, `teams`, `invitations`, `keys` (API kalitlar), `channels`, `rules`,
`registry` (servis reyestri: retire/restore/purge), `settings`, `audit`,
`setup`, `account`.

---

## 6. Funksiyalar qanday ishlaydi

### 6.1 Ingest (qabul qilish)

- OTLP/protobuf va OTLP/JSON, gzip bilan. JSON'dagi hex ID'lar ham to'g'ri o'qiladi.
- **Ring buffer + WAL**: collector qayta ishga tushsa ham ma'lumot yo'qolmaydi;
  backpressure bor.
- **Kvota**: har bir API kalitga alohida limit (`internal/ingest/quota.go`).
- **Error rules**: "404 xato emas", "falon exception xato emas" (ixtiyoriy xabar sharti bilan) —
  collector'da qo'llanadi, konsolda Applications → "Not errors" (`/api/v1/error-rules`).
  Undan oldin server javobi `HELIOS_ERROR_HTTP_STATUS` (standart `400-505`, klassik APM kabi)
  oralig'ida bo'lsa span xato deb belgilanadi (`helios.error.detected=http_status`).
- **Tail sampling** (`internal/sampler`): qaror trace tugagandan keyin
  qilinadi — xatolar va sekinlar saqlanadi, bir xil muvaffaqiyatlilar
  kamaytiriladi.

### 6.2 Service graph

Collector client span'ni u chaqirgan server span bilan 10 soniyalik oynada
moslaydi. Span chiqarmaydigan DB, broker, tashqi API — `db.system`,
`messaging.system` yoki `peer.service` orqali aniqlanadi va xaritada
`infrastructure` sifatida chiziladi. Nomi yo'q chaqiruv tashlanadi (hostname
dan soxta tugun yasalmaydi).

### 6.3 So'rovlarni baholash (request grading)

Har bir so'rov o'zining odatiy narxiga nisbatan baholanadi: o'tgan haftadagi
o'z medianasi; **3x — slow, 5x — very slow, 10x — stalled**. Xato bo'lgan
so'rov faqat "failed" hisoblanadi, qanchalik tez bo'lsa ham. Percentile emas,
chunki percentile "dum qayerda" deydi, "unda nechta odam bor" demaydi.

### 6.4 Biznes tranzaksiyalar

Har bir trace'ning root operatsiyasi alohida yig'iladi, 45 kun saqlanadi.
`GET /orders/8412` va `GET /orders/8413` → bitta `GET /orders/{id}`
tranzaksiya. Transaction rules (`/api/v1/transaction-rules`) va thresholds
bilan qo'lda sozlash mumkin. Tafsilotda vaqt **exclusive** o'lchanadi (span
minus bolalari).

### 6.5 Baseline, anomaliya, change-point

- **Baseline** — Holt-Winters (daraja, trend, takrorlanuvchi shakl). Og'ish
  prediction interval'ning karralisi sifatida beriladi.
- **Change-point** — CUSUM: siljish *qachon boshlangani*ni topadi, qachon
  sezilarli bo'lganini emas.
- `/api/v1/anomalies`, `/api/v1/predictions` — anomaliyalar va kutilayotgan
  nosozliklar.

### 6.6 RCA (ildiz sabab)

`POST /api/v1/rca` — simptomdan service graph bo'ylab 3 hopgacha pastga
yuradi, har bir nomzodni to'rt had bilan baholaydi:

| Had | Og'irlik |
|-----|----------|
| Korrelyatsiya | 0.30 |
| Simptom o'zgarishining qancha qismini tushuntiradi | 0.35 |
| Birinchi bo'lib o'zgarganmi | 0.20 |
| Yaqin deploy/config o'zgarishi | 0.15 |

Nomzod servis yoki **chaqiruv** bo'lishi mumkin (PostgreSQL, Redis o'zi span
bermaydi). Barcha og'irlik va oraliq qiymatlar javobda bor — konsolda ular
yig'indisi ballga aynan teng ko'rinadi.

### 6.7 Deterministik tergov (causal + investigate)

`internal/causal` va `internal/investigate` incident uchun quyidagilarni
hisoblaydi:

- **Root cause** va root score, **first bad event** (birinchi yomon hodisa).
- **Causal graph** va **blast radius** (kim ta'sirlangan).
- **Evidence** (dalillar), **timeline**.
- **DNA** — servisning "barmoq izi", har bir tushuntirishga kirish ma'lumoti.
- **Fingerprint** — xatolarni issue'larga guruhlash (`/api/v1/issues`).
- **Chronic** — surunkali muammolar (signal belgisi).
- **Health** — servis sog'ligi bahosi; **severity** tasnifi.
- **Autopsy** — incident yopilgandan keyingi tahlil.
- **DB statement'lar** o'z p95'iga nisbatan: 5 ms → 340 ms bo'lgan so'rov
  topiladi; `EXPLAIN (GENERIC_PLAN)` buyrug'i tayyorlanadi (MySQL/MariaDB uchun
  ham). Bir so'rovda 15 marta chaqirilgan statement — **N+1**.
- Maxfiy kalitlar (parol, token) natijada **redact** qilinadi.

Worker har tikda ko'pi bilan 10 ta ochiq incidentni qayta tergov qiladi;
tergov yoshining 1/12 qismida eskiradi (5 daqiqa → 6 soat).

### 6.8 Playbook'lar

`internal/playbook` — qoidalar dvigateli: o'lchovlar ustida predikat, mos
kelsa — tayyor diagnostika va tuzatish qadamlari. Matn o'ylab topilmaydi,
bir xil dalil → bir xil maslahat. `/services/{name}/playbook`,
`/incidents/{id}/playbook`.

### 6.9 Alerting

Qoida turlari: `threshold`, `baseline_deviation` (Holt-Winters bandidan
og'ish), `heartbeat` (servis jim bo'lib qoldi), `health`, `log_match`, `synthetic`.

Holat mashinasi: `ok → pending → firing → resolved`, faqat `firing`
xabar yuboradi. Atrofidagilar:

- **Dedup** — qoida+servis+muhit+operatsiya fingerprint'i.
- **Guruhlash** — bir deploy 6 servisni buzsa, bu bitta hodisa.
- **Silence** — matcher, sabab, muallif, muddat; haftalik takrorlanish.
- **Eskalatsiya** — hech kim ack qilmasa ikkinchi kanallar.
- **Sabab muzlatiladi** — yongan paytdagi RCA saqlanadi.

Evaluator `helios serve` ichida har 30 soniyada ishlaydi, PostgreSQL advisory
lock bilan (ikki replika ikki marta xabar yubormaydi).

**Kanallar**: **Telegram** (asosiy; long polling — kiruvchi port, DNS, TLS
kerak emas; xabarda RCA xulosasi va **Acknowledge / Silence 1h / Open**
tugmalari, bosilganda xabar joyida tahrirlanadi), webhook, Slack, email.
Hammasi bitta navbat, retry va receipt'lar bilan (`/api/v1/notifications`).
Kanal va qoidalar konsolda saqlanadi, `.env`da emas.

### 6.10 Incidentlar va postmortem

- Alert yonganda incident ochiladi, RCA unga muzlatiladi, alert tiklanganda
  yopiladi. **Bitta alert — bitta incident** (partial unique index).
- Silence qilingan alert ham incident ochadi (xabar yuborilmaydi, lekin
  yoziladi).
- Bitta timeline: izoh, status, tayinlash. Qayta ochish mumkin.
- **Postmortem** — Markdown, HELIOS bilganidan yaratiladi, faqat inson
  to'ldiradigan joylar belgilanadi.
- **Incident Center**: kritik servislar, anomaliyalar, potentsial nosozliklar,
  top root cause'lar, so'nggi deploylar.
- **Annotations** — grafikka deploy, texnik ish, load test belgilari.

### 6.11 SLO va error budget

SLO — gap: *"checkout so'rovlarining 99.9% i 30 kunda 300 ms dan tez
muvaffaqiyatli"*. 99.9% / 30 kun = 43 daqiqa xato ruxsati.

- Indikator: **availability** yoki **latency** (xato hech qachon "yaxshi" emas).
- Subyekt: **servis** yoki **tranzaksiya** (bir necha servis bo'ylab).
- Latency chegarasi qat'iy narvondan (5 ms … 10 s) — chunki hisoblar yozish
  vaqtida daqiqalik oldindan yig'iladi.
- **Multi-window, multi-burn-rate**: 14.4x, 6x, 3x, 1x juftliklari; uzun va
  qisqa oyna ikkalasi ham oshishi kerak.
- Konsol SLO'larni **qolgan budget** bo'yicha saralaydi; burndown grafigi.

### 6.12 Deploy xavfsizligi

- **Change ingest**: `POST /api/v1/ingest/changes` — pipeline deployni
  yozadi. Turlar: `deploy`, `rollback`, `config`, `feature_flag`, `scale`,
  `infrastructure`, `manual`. Noma'lum maydon rad etiladi.
- **Telemetriyadan deploy** (`internal/versionwatch`): pipeline yozmasa ham,
  xizmat span'larida oldingi bir soatda bo'lmagan `service.version` paydo
  bo'lsa (o'sha soatda boshqa build xizmat qilgan), `source: telemetry` deploy
  yoziladi: vaqti birinchi span, `previous_version`, `metadata.first_trace_id`.
  `deployment.environment` yo'q yoki oldin jim bo'lgan xizmat o'tkaziladi.
- **Deploy verdict** (`internal/deploywatch`): har bir deploy 15 daqiqadan
  keyin avtomatik baholanadi — yangi build eskisi bilan operatsiyama-operatsiya
  solishtiriladi (`service.version` bo'lmasa vaqt bo'yicha). Natija:
  `regressed`, `improved`, `unchanged`, `insufficient`; `/changes`da belgi,
  regressiya `HELIOS_DEPLOY_CHANNELS` ga yuboriladi.
- **Releases**: `/services/{name}/releases` — versiyalarni solishtirish.

### 6.13 Loglar va metrikalar

- Loglar OTLP orqali; **trace ↔ log** bog'lanishi (trace_id bo'yicha).
- **Pattern'lar** ingest vaqtida hisoblanadi (`internal/logs`).
- `/logs/root-cause` — logdan sabab izlash; `/logs/tail` — SSE live tail.
- Metrikalar: nomlar, seriyalar, agregatsiya (avg, median, quantile...),
  atribut bo'yicha guruhlash.

### 6.14 Tahlil asboblari

- **Latency heatmap** (`/analysis/heatmap`) — sekin bandni tanlasangiz,
  exemplar trace'lar.
- **Attribute diff** (`/analysis/attributes`) — sekin/xato so'rovlarda qaysi
  atribut boshqacha.

### 6.15 Live (SSE)

`/api/v1/stream` — konsol bitta ulanish ochadi va polling'ni to'xtatadi.
`hello`, `services` (rollup o'zgarganda), `changes` freymlari, har 20 s
izoh. `Last-Event-ID` qo'llab-quvvatlanadi. Ulanish bo'lsa sarlavhada
**live** yoziladi.

### 6.16 Haftalik hisobot

`internal/report`: dushanba ertalab qisqa xabar — nima yomonlashdi, nima
buzildi, nima hali buzuq. `/api/v1/reports/weekly`, `/send`.

### 6.17 Dashboardlar va saqlangan ko'rinishlar

`/api/v1/dashboards` — panel manbalari `/api/v1/panel-sources`.
`/api/v1/views` — saqlangan ko'rinishlar. Command palette bilan tez o'tish.

### 6.18 Servis hayot sikli

- **Retire** — qaytariladigan, servisni yashiradi (`/registry/{name}`,
  `/restore`).
- **Purge** — qaytarib bo'lmaydi, 11 ta ClickHouse jadvalidan o'chiradi;
  himoya tekshiruvlari bor.

---

## 7. Xavfsizlik va foydalanuvchilar

- Har bir endpoint (`/api/v1/health` dan tashqari) credential talab qiladi:
  konsol uchun session cookie, mashina uchun API kalit.
- **Rollar**: `viewer` → `editor` → `admin` → `owner`. Har bir endpoint o'z
  ruxsatini tekshiradi (masalan `telemetry:read`, `services:write`, `slo:read`).
- **Jamoalar** va **servis scoping**: foydalanuvchi faqat o'z jamoasi
  servislarini ko'radi; ilova o'z qatorlarini tanlaydi, hech qachon redact
  qilmaydi.
- **Taklifnomalar** (invitations) — token orqali ro'yxatdan o'tish.
- **Sessiyalar** — ko'rish va bekor qilish.
- **Audit log** — har bir o'zgartiruvchi so'rov yoziladi (`/admin/audit`).
- Owner parolini yo'qotsangiz: `helios bootstrap --reset-password`.

---

## 8. Ishlatish (operations)

- **Retention tiers** — signal turiga qarab saqlash muddati (raw span'lar
  7 kun, tranzaksiyalar 45 kun, rollup'lar uzoqroq). Tafsilot: `operations.md`.
- **Backup** — `pg_dump -Fc` + ClickHouse `BACKUP DATABASE`, manifest
  (migratsiya versiyasi, digest, qator soni). `make restore` digest mos
  kelmasa, sxema yangi bo'lsa yoki baza bo'sh bo'lmasa rad etadi.
  `make backup-verify` — vaqtinchalik bazaga tiklab solishtiradi, hech narsani
  buzmaydi. Cluster uchun: `scripts/backup-cluster.sh`.
- **Self-monitoring** — HELIOS o'zini ham kuzatadi (strukturali loglar,
  `internal/telemetry`).
- **pprof** — `HELIOS_PPROF_ADDR` bilan alohida portda.
- **Cluster host agent** — `deploy/cluster/agent.yml`, host/konteyner
  metrikalari uchun (`HELIOS_AGENT_ENABLED`).
- **Konfiguratsiya** — faqat `.env`. O'zgarishdan keyin
  `docker compose up -d --force-recreate`.

---

## 9. Kod tuzilishi

| Yo'l | Mazmuni |
|------|---------|
| `cmd/helios` | API + konsol + migrate + bootstrap |
| `cmd/helios-collector` | Ingest |
| `internal/otlp` | OTLP qabul va decode |
| `internal/pipeline` | Ring buffer, WAL, batch, backpressure |
| `internal/ingest` | gRPC, kvota, error rules, change event'lar |
| `internal/sampler` | Tail sampling |
| `internal/servicegraph` | Client/server span moslash |
| `internal/storage` | ClickHouse va PostgreSQL, migratsiyalar |
| `internal/api` | REST handler'lar, routing, validatsiya |
| `internal/console` | SPA'ni bir origin'da xizmat qilish |
| `internal/auth` | Login, sessiya, API kalit, RBAC, audit |
| `internal/model` | Domen turlari (baholash, tranzaksiya, deploy verdict...) |
| `internal/intelligence` | Baseline, change-point, korrelyatsiya, RCA |
| `internal/causal` | Blast radius, DNA, fingerprint, health, predict, severity |
| `internal/investigate` | Incident tergovi, autopsy, worker |
| `internal/playbook` | Playbook qoidalari |
| `internal/analysis` | Heatmap va attribute diff arifmetikasi |
| `internal/alerting` | Qoidalar, holat mashinasi, silence, evaluator |
| `internal/notify` | Telegram, webhook, Slack, email |
| `internal/slo` | Budget, burn rate, oynalar |
| `internal/incident` | Incident hayoti, timeline, postmortem |
| `internal/logs` | Log pattern'lari |
| `internal/deploywatch` | Deploy verdict |
| `internal/provision` | Yangi servisga SLO va qoidalar |
| `internal/report` | Haftalik hisobot |
| `internal/setup` | Quick setup snippet va holat |
| `internal/parallel` | Mustaqil o'qishlarni parallel bajarish |
| `internal/telemetry` | HELIOS'ning o'z observability'si |
| `web/console` | React konsol |
| `web/landing` | Marketing sayti (~5 kB JS) |
| `deploy/` | ClickHouse config, cluster, helm, gateway, agent |

---

## 10. Olib tashlangan va qilinmagan narsalar

**2026-10-16 da olib tashlandi** (yengillashtirish): continuous profiling,
code intelligence (repo indekslash, blame), webhook action'lar, analytics
query tili, business journeys, diagnostic sessions, o'xshash incidentlarni
saralash, sintetik estate generatori.

**Ataylab qurilmagan** (`APM.md`): Kafka orqali ingest, ML anomaliya
aniqlash, saqlash darajasidagi multi-tenancy, SSO.

**Ochiq ishlar** — [`../TODO.md`](../TODO.md): deploy gate'ni pipeline'larga
qo'shish, `.env`ni gitdan chiqarish, cluster backup'ni cron'ga qo'yish, ba'zi
sahifalarni brauzerda tekshirish, keyingi g'oyalar (BubbleUp, Telegram ChatOps,
alert sifati hisoboti, eBPF, telemetriya narxi).
