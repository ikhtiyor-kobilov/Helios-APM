# Docker konteynerlari va host metrikalari

Span'lar so'rov **qancha kutganini** ko'rsatadi, lekin **nima uchun**
kutganini emas. Konteyner o'z CPU limitiga urilgan bo'lsa, xotirasi tugagan
bo'lsa yoki host'ning o'zi band bo'lsa, span'da buning izi yo'q — faqat
latency oshadi. Bu qo'llanma o'sha qismni OpenTelemetry Collector'ning ikkita
receiver'i bilan to'ldiradi:

- `docker_stats` — har bir konteynerning CPU'si (limitiga nisbatan), CPU
  throttling, xotirasi;
- `hostmetrics` — host'ning CPU, xotira va disk bandligi.

Ilova kodi ham, Dockerfile ham o'zgarmaydi. Tayyor agent — `deploy/agent`.

## 1. HELIOS nimani o'qiydi

| Metrika | RCA'da nima bo'ladi |
|---|---|
| `container.cpu.utilization` ÷ `container.cpu.limit` (limit bo'lmasa `container.cpu.logical.count`) | konteyner CPU'si oynaning kamida choragida 85% dan yuqori tursa — **saturation** |
| `container.cpu.throttling_data.throttled_periods` ÷ `…periods` | davrlarning 25% i throttle bo'lsa — **saturation** va `CPU_THROTTLING` playbook |
| `container.memory.percent` | 85% dan oshsa — **saturation**, `MEMORY_PRESSURE` |
| `container.memory.fails` oynada o'ssa | xotira limitiga urilgan — **saturation** (faqat cgroup v1) |
| `system.cpu.utilization` (`idle` dan tashqari hammasi) | host CPU'si, xuddi shunday: yadro-namunalarning kamida choragida |
| `system.memory.utilization` (`state=used`) | host xotirasi |
| `system.filesystem.utilization` (read-only mount'lardan tashqari) | disk to'lishi |

Ikki narsa ataylab **o'qilmaydi**:

- `container.cpu.utilization` yolg'iz kelsa. Bu bitta yadroga nisbatan foiz
  (250 = ikki yarim yadro): yadrolar soni yonida bo'lmasa, 90 ning yaxshi yoki
  yomonligini aytib bo'lmaydi.
- `container.cpu.shares` — bu sozlama (1024), o'lchov emas.

**Nega chorak, peak emas.** CPU sakraydi. 0.75 yadro limitli API bo'sh
turadi-yu, har 2–3 daqiqada bitta 15 soniyalik namunada limitiga chiqadi;
peak bo'yicha u har o'n daqiqalik oynada "to'lgan" bo'lardi va har bir
incident'da root cause nomzodi bo'lib chiqardi. Host'da bundan ham yomon:
`hostmetrics` har bir yadroga alohida qator yuboradi, va eng past `idle` —
eng band yadroning eng band namunasi. Chorak — throttling ulushi baholanadigan
25% chizig'ining o'zi.

**Throttling nega alohida.** `--cpus 2` bilan ishlayotgan konteyner 16
yadroli host'da atigi 12% band ko'rinadi, lekin har 100ms davrning boshida
kvotasini tugatib, qolgan vaqt kutib turadi. Ko'pincha sababi — runtime
host'ning 16 yadrosini ko'rib, 16 ta thread ochgani (`GOMAXPROCS`, JVM'ning
`ActiveProcessorCount`, worker soni). Yechim CPU saturation'nikidan boshqa,
shuning uchun playbook ham boshqa.

## 2. Ishga tushirish

Tayyor agent repozitoriyda: [`deploy/agent`](../../deploy/agent). Uni har bir
Docker host'da bir marta ishga tushirasiz, HELIOS host'ining o'zida ham:

```bash
cd deploy/agent
cp .env.example .env
docker compose up -d
```

`.env` da uchta qiymat:

| O'zgaruvchi | Qachon o'zgartiriladi |
|---|---|
| `HELIOS_OTLP_ENDPOINT` | agent HELIOS'dan boshqa host'da bo'lsa: `http://<helios-host>:4318` (HELIOS tomonda `HELIOS_BIND_IP=0.0.0.0`) |
| `HELIOS_API_KEY` | HELIOS'da `HELIOS_INGEST_REQUIRE_KEY=true` bo'lsa |
| `DOCKER_GID` | `getent group docker \| cut -d: -f3` 999 bo'lmasa |

Agent `network_mode: host` bilan ishlaydi: HELIOS host'ida OTLP porti faqat
`127.0.0.1` da ochiq, unga bridge tarmoqdan yetib bo'lmaydi; host metrikalari
ham host'ning haqiqiy hostname'i bilan keladi, konteyner ID'si bilan emas.
Limit — 0.25 yadro va 128 MiB.

Konfiguratsiya — [`otel-agent.yaml`](../../deploy/agent/otel-agent.yaml); har
bir yoqilgan metrika va processor yonida nega kerakligi yozilgan. Tahrirlash
odatda kerak emas.

## 3. Konteyner qaysi servis nomi bilan keladi

HELIOS metrikani servisga `service.name` orqali bog'laydi. Agent uni shu
tartibda qo'yadi, birinchi topilgani yutadi:

1. konteynerning `OTEL_SERVICE_NAME` environment o'zgaruvchisi — instrument
   qilingan ilovada bu span'lardagi nomning o'zi, shuning uchun konteyner CPU'si
   aynan o'sha servisning span'lari yoniga tushadi;
2. Compose servis nomi (`com.docker.compose.service` label'i) — baza, Redis,
   nginx kabi o'zi telemetriya yubormaydigan konteynerlar uchun;
3. konteyner nomi.

Host metrikalari `infra` nomi bilan keladi: host hech qaysi servisga tegishli
emas, nomsiz esa ular `unknown_service` bo'lib qolardi va ko'rish huquqi
(scope) ularni hech kimga ko'rsatmasdi.

`io.helios.role=self` label'i bor konteynerlar tashlanadi. HELIOS'ning
`docker-compose.yml` idagi hamma servis va agentning o'zi shu label'ni oladi:
HELIOS kuzatilayotgan ilovalar haqida gapiradi, o'zi haqida emas. Label faqat
konteyner **qayta yaratilganda** qo'shiladi — eski HELIOS konteynerlari
`make up` gacha ro'yxatda ko'rinishi mumkin.

## 4. Docker API versiyasi

`docker_stats` standart holatda API 1.25 bilan so'raydi; Docker 25+ undan
pastini rad etadi: `client version 1.25 is too old. Minimum supported API
version is 1.40`. Agentda `api_version: "1.44"` qo'yilgan. Undan eski Docker'da
(`docker version` → `API version`) qiymatni o'sha versiyaga tushiring.

## 5. Tekshirish

Bir-ikki daqiqadan keyin metrika explorer'da `container.cpu.utilization`
servis nomlari bilan ko'rinishi kerak. Nomsiz (`unknown_service`) bo'lib
kelsa, agent eski: `deploy/agent` dagi konfiguratsiya uchala nom manbasini
ham sinaydi (3-bo'lim).

Konteyner va host nomlari servislar ro'yxatida ham paydo bo'ladi (`postgres`,
`redis`, `infra`...), lekin ularga **avtomatik SLO va qoidalar yozilmaydi**:
bu himoya faqat span yuborgan servisga beriladi. Metrika yoki log'ning
o'zi so'rov emas, va DB konteynerining "availability"si hech qachon ma'lumot
ko'rmaydi. `unknown_service` ga ham yozilmaydi — unga nomsiz agentlarning
hammasi tushadi.

Throttling'ni qo'lda ko'rish:

```sh
docker compose exec <servis> cat /sys/fs/cgroup/cpu.stat
```

`nr_throttled` / `nr_periods` — HELIOS hisoblaydigan ulushning o'zi.
HELIOS uni oynada kamida 300 ta davr (100ms'lik davrda 30 soniya ishlash)
bo'lgandagina baholaydi: bo'sh turgan konteyner bir necha o'nta davr ishlaydi,
va 22 tadan 4 tasi throttle bo'lgani hech narsa demaydi.

## 5a. Agentning o'zi (OpAMP)

Agent konteynerida collector **OpAMP supervisor** ichida ishlaydi
(`deploy/agent/Dockerfile`, `supervisor.yaml`; image host'ning o'zida
`docker compose up -d --build` bilan yig'iladi). Supervisor agent haqida
HELIOS'ga hisobot beradi: versiyasi, qaysi host'da ishlashi, sog'lig'i (har
pipeline va komponent bo'yicha) va amaldagi konfiguratsiyasi. Hisobot OTLP
bilan bir manzilga (`/v1/opamp`) va bir kalit bilan boradi; konsolda
**Administration → Agentlar**. HELIOS konfiguratsiyadagi parol, token, kalit,
DSN va URL ichidagi parolni (ichma-ich yoki ko'p qatorli bo'lsa ham) saqlashdan
oldin `[REDACTED]` bilan almashtiradi; YAML bo'lmagan fayl umuman saqlanmaydi.
Ko'pi bilan 1000 ta agent saqlanadi (yangisiga `429`). HTTP orqali agent
to'xtaganda xabar bermaydi, shuning uchun sahifa "o'chdi" demaydi, oxirgi
hisobot vaqtini ko'rsatadi.

**Masofadan sozlash.** Agent sahifasida (Batafsil → Masofadan sozlash) uchta
qiymatni o'zgartirsa bo'ladi: konteynerlarni o'qish oralig'i (`docker_stats`),
hostni o'qish oralig'i (`hostmetrics`) va agentning log darajasi. Erkin YAML
yo'q: collector faylidagi bitta xato qator host'dan keladigan hamma ma'lumotni
to'xtatadi. Agent yangi qiymatni keyingi hisobotida (30 soniya ichida) oladi,
supervisor uni `otel-agent.yaml` ustidan qo'llaydi. Collector qabul qilmasa,
supervisor oxirgi ishlagan konfiguratsiyaga qaytadi va collector yozgan xato
sahifada o'zgarmasdan ko'rinadi. Qiymat bo'sh qoldirilsa, fayldagisi ishlaydi.
O'zgartirish `settings:write` (admin) talab qiladi va audit'ga yoziladi.

Supervisor agent id'sini va oxirgi ishlagan konfiguratsiyani `supervisor`
volume'ida saqlaydi: qayta ishga tushganda o'sha agent bo'lib qoladi.
`opamp` kengaytmali eski agent (supervisor'siz) ham hisobot beradi, lekin
uni HELIOS'dan o'zgartirib bo'lmaydi; sahifa buni aytadi.

Yangi agentga o'tish: `cd deploy/agent && docker compose up -d --build`.
Eski agent ro'yxatda o'z id'si bilan qoladi (endi hisobot bermaydi), yangisi
bir daqiqa ichida paydo bo'ladi. HELIOS collector'i bu versiyadan eski bo'lsa,
agent log'ida `/v1/opamp` uchun 404 ko'rinadi; metrikalar baribir ketaveradi.

## 6. RCA'da host

Incident'da **hamma yo'l birdek sekinlashsa** va xato ham, to'lgan servis
ham bo'lmasa, HELIOS hech bir servisni root cause deb ko'rsatmaydi va buni
eslatmada aytadi. Host metrikalari kelayotgan bo'lsa, eslatma aniqroq bo'ladi:

- host limitga yetgan bo'lsa — uni nomi va resursi bilan ataydi
  (`master (CPU at 97%)`): bitta Docker host'dagi hamma konteyner bir CPU'ni
  bo'lishadi, va umumiy sabab eng ehtimoli shu;
- host'lar o'lchangan-u, hech biri limitda bo'lmasa — noma'lum qolgani faqat
  tarmoq va DNS ekanini aytadi.

Host'lar incident servislari bilan cheklanmay o'qiladi (host hammasini
ko'taradi), lekin ko'rish huquqi bilan cheklanadi: `infra` ni ko'ra olmaydigan
foydalanuvchi eslatmada host'ni ko'rmaydi.

## 7. Bu host'da sinalgan

2026-09-30 da shu konfiguratsiya `otel/opentelemetry-collector-contrib:0.120.0`
bilan Docker 29.8.1 ustida ishga tushirildi va chiqishi HELIOS'ning saturation
hisobidan o'tkazildi. Eski hisob host'ni "CPU 99%" (`idle` qatori) va
`helios-api` ni "CPU 49%" (bir yadroning 0.49 foizi) deb o'qigan bo'lardi;
yangisi — 12.7% va 0.7% (0.75 yadro limitiga nisbatan). Ikkala so'rov
(servis resurslari va host'lar) shu nuqtalar ustida ClickHouse 24.8'da
ishlatildi; 100% ga to'la read-only squashfs qatori natijaga kirmadi.

Shu kuni keyinroq konfiguratsiya **deploy qilingan stack** (`22ce7cb`) ga
ulandi: `docker_stats` va `hostmetrics` `:4318` orqali keldi, nomlar kutilgandek
tushdi (`helios-api` → `helios`, host → `infra`, DB'lar Compose nomi bilan), va
servis resurslari hamda host so'rovi jonli ClickHouse'da ishladi — host
`master`, `helios-api` ning throttling ulushi oynada 16%. Ikki narsa ochildi:
metrika yuborgan har bir nomga avtomatik SLO yozilayotgan edi (tuzatildi, 5-bo'lim),
va konteyner CPU'si bitta 15 soniyalik namunaning peak'idan baholanardi
(tuzatildi, 1-bo'lim: endi oynaning choragida ushlab turilgan daraja).
