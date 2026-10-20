# HELIOS — production readiness (2026-10-20)

`docs/change.md` bo'yicha qilingan ishning yakuni. Boshlang'ich holat —
[`2026-10-20-baseline.md`](2026-10-20-baseline.md). Bu hujjatda faqat
tekshirilgan narsa "bajarildi" deb yozilgan; dalil yo'q joyda **Not verified**.

Kod: `4fdea8e` dan keyin 17 commit (oxirgi ikkitasi — shu hujjat). Go: barcha paketlar `go vet` va
`go test` dan o'tadi (`-race`siz — bu hostda gcc yo'q, CI'da `-race` bilan).
Konsol: 122 fayl, 1013 test, `tsc` va `knip` toza.

## 1. Nima qilindi (fayllar bilan)

| Commit | Nima | Asosiy fayllar |
|---|---|---|
| `2e9a854` | Business transactions ro'yxati, Tiers & Nodes | `routes/Transactions.tsx`, `routes/Tiers.tsx`, `transactions/filter.ts` |
| `15079ca` | Errors & exceptions, Remote services, Performance, Events & problems ilova ichida; detektorlar `?app=` bilan | `routes/Errors.tsx`, `routes/Performance.tsx`, `routes/RemoteServices.tsx`, `api/investigation_routes.go` |
| `b397262` | `/api/v1/ready`, `X-Request-ID`, worker holati, `/api/v1/system`, Admin → System health | `api/ready.go`, `api/system.go`, `telemetry/workers.go`, `routes/admin/System.tsx` |
| `73f4baa` | Sampling yoqilganda rollup/SLO har bir span'ni sanaydi (migratsiya 017) | `sampler/sampler.go`, `clickhouse/span_writer.go`, `migrations/017_unsampled_rollups.sql` |
| `f848b93` | ClickHouse read budget (422), OpenAPI + har bir route uchun authz testi, fuzz, ingest'da maxfiy ma'lumotni olib tashlash | `clickhouse/budget.go`, `docs/openapi.json`, `api/openapi_test.go`, `otlp/attributes.go` |
| `7ec404e` | CI: govulncheck, gitleaks, npm audit, SBOM, image digest, deploy `/ready`ni kutadi; deploy gate xato tokenda yopiladi | `.gitlab-ci.yml`, `.github/workflows/ci.yml`, `.gitleaks.toml`, `scripts/deploy-gate.sh` |
| `e9cf6cb` | Ilova kartasida SLO/incident/deploy/yangilik, jadval ko'rinishi; waterfall to'liqsizligini aytadi, katta trace bo'lib chiziladi | `routes/Applications.tsx`, `routes/appExtras.ts`, `trace/waterfall.ts` |
| `3bac861` | RCA ishonchliligi (`conclusive/ambiguous/insufficient`), top-1/top-3 o'lchovi, RCA versiyasi | `investigate/certainty.go`, `investigate/accuracy_test.go` |
| `518bffe` | Breadcrumbs, command palette'da "Recent" | `shell/crumbs.ts`, `shell/recent.ts` |
| `ce220c9` | Qayta yuborilgan batch bir marta saqlanadi (dedup token, migratsiya 018); WAL buzilishi sanaladi | `clickhouse/dedup.go`, `pipeline/ingress.go`, `migrations/018_insert_deduplication.sql` |
| `6e882e3` | Osilib qolgan insert WAL'ga o'tadi; failure drill | `pipeline/batcher.go`, `scripts/failure-drill.sh`, `docs/failure-matrix.md` |
| `cf0039b`, `9f9ac48` | Brauzerda topilgan CSS xatolari (qator uslublari, telefonda top bar) | `routes/*.tsx`, `shell/shell.css` |
| `1926701` | Restore "bo'sh"ni to'g'ri aniqlaydi; migrate birinchi ishga tushishdagi race'dan omon qoladi | `scripts/restore.sh`, `cmd/helios/retry.go` |

**Migratsiyalar:** ClickHouse 017 (`spans_unsampled` Null jadval va 6 ta twin
view), 018 (`non_replicated_deduplication_window` 17 ta jadvalda). Ikkalasi
ham ma'lumotni o'chirmaydi va qayta ishga tushirilsa zararsiz. PostgreSQL
o'zgarmadi.

**API kontrakti:** yangi endpointlar — `/ready`, `/system`; yangi maydonlar —
`request_id` (har bir xatoda), `sampling` (`/health`), `certainty`
(investigation), `algorithm` (RCA); yangi xato kodlari — `422 query_budget`,
`503 query_timeout`; `?app=` endi `/anomalies` va `/predictions`da ham.
Eskilari o'zgarmagan.

## 2. Topilgan va tuzatilgan xatolar (haqiqiy, dalil bilan)

1. **Dublikat ingest.** WAL qayta yuborishi rollup'larda ikki marta sanalardi
   (kodda "chidamli" deb noto'g'ri yozilgan edi). Real ClickHouse'da tuzatish
   isbotlandi.
2. **SIGKILL'da ma'lumot yo'qolishi.** ClickHouse javob bermasa insert
   cheksiz osilib, butun batch xotirada turardi: 2000 dan 1350 tasi yo'qoldi.
   Tuzatildi → 1900/2000 saqlandi (faqat ring buffer, hujjatlashtirilgan).
3. **Sampling SLO'ni buzardi.** Saqlangan trace'lardan hisoblangani uchun
   error rate 10 baravargacha oshib ko'rinishi mumkin edi.
4. **Maxfiy ma'lumot sizishi.** `DB_PASSWORD=...` redaction'dan o'tib ketardi
   (fuzz topdi); ingest'da redaction umuman yo'q edi.
5. **Kam trafikli ilova uchun "og'ish yo'q".** Detektor faqat estate'ning eng
   band 12 servisini ko'rardi.
6. **Deploy gate.** Eskirgan token gate'ni jimgina ochib yuborardi.
7. **Restore drill bajarib bo'lmas edi**, va **migrate birinchi bootda
   yiqilardi** (API ishga tushmasdi).
8. Konsolda: ruxsat kech kelganda yon so'rovlar hech qachon bajarilmasdi;
   to'lib ketgan SLO budjeti "—" bo'lib ko'rinardi; telefonda top bar
   sarlavhani bosib qolardi.

## 3. Qabul mezonlari (change.md §27)

### UI

| Mezon | Holat | Dalil |
|---|---|---|
| Barcha asosiy sahifalar real API bilan | **Bajarildi** | Drill stack'da (real ClickHouse/PostgreSQL) 9 sahifa ochildi, xato yo'q |
| Application konteksti navigatsiyada saqlanadi | **Bajarildi** | Sidebar `?app` ni olib yuradi; breadcrumbs faqat umumiy parametrlarni; testlar |
| Xarita tugun/edge'lari detail sahifalarga olib boradi | Avvaldan bor | `ServiceMap.test.tsx` |
| BT detail tegishli trace'larni ochadi | Avvaldan bor | `TransactionView` snapshots |
| Trace → log, DB call, RCA | Avvaldan bor | `TraceDetail` |
| Filter va vaqt oralig'i izchil | **Bajarildi** | URL'da; `crumbs.test.ts` |
| Loading/empty/error/stale/no-data holatlari | **Bajarildi** | Har bir yangi sahifa testlari; System health "yo'q"/"o'qib bo'lmadi"ni ajratadi |
| Katta jadval va waterfall | **Qisman** | Jadvallar 50 qatorlik sahifalar; waterfall 300 qatorlik bo'laklar. Haqiqiy virtualizatsiya yo'q |
| Klaviatura va accessibility | **Qisman** | Semantik jadvallar, `aria-pressed`, `role=note`, breadcrumbs `aria-current`. Ekran o'quvchi bilan **Not verified** |
| Dark/light va barcha tillar | **Bajarildi** | Tun va kun mavzusi 1440px'da ko'rildi; 3 tilda kalitlar (catalogue testi) |

### Backend

| Mezon | Holat | Dalil |
|---|---|---|
| Ingest failure semantics hujjatlashtirilgan | **Bajarildi** | `operations.md` "Delivery semantics", `failure-matrix.md` |
| WAL recovery va disk-full testlari | **Qisman** | WAL recovery drill'da bajarildi; disk-full faqat unit test |
| Duplicate ingest va rollup to'g'riligi | **Bajarildi** | `TestWriters_ARetriedBatchIsStoredOnce`, drill (unique = total) |
| ClickHouse query budget va timeout | **Bajarildi** | `TestQueries_ReadBudgetStopsAWideRead` (real CH) |
| SLO hisoblari testlangan | Avvaldan bor + sampling tuzatishi | `internal/slo`, `TestSpanWriter_SampledOutSpansReachTheRollupsOnly` |
| RCA evidence va noaniqlik holatlari | **Bajarildi** | `TestAccuracy_*`: top-1 11/11, top-3 11/11, ishonch bilan noto'g'ri 0 |
| Alert va incident lifecycle idempotent | Avvaldan bor | partial unique index, `TestFiringIsAnnouncedOnce...` |
| API contract testlari | **Bajarildi** | `docs/openapi.json` + `TestOpenAPI_*`; Redocly lint toza |
| Authorization barcha muhim resurslarda | **Bajarildi** | 113 route: anonim 401, viewer 403 |
| Secret redaction va audit | **Bajarildi** | Ingest redaction + fuzz; audit avvaldan |

### Operations

| Mezon | Holat | Dalil |
|---|---|---|
| CI/CD muvaffaqiyatli ishlaydi | **Not verified** | Konfiguratsiya yangilandi; lokal tekshirildi (vulncheck, gitleaks, npm audit, YAML). Pipeline GitLab'da hali ishlamagan — push kerak |
| Staging smoke testlari | **Not verified** | Staging yo'q; o'rniga izolyatsiyalangan drill stack'da smoke |
| Load test natijalari | **Qisman** | `operations.md` "Capacity" (avvalgi o'lchov); decode benchmark ~260k span/s. Yangi load test yo'q |
| Failure-injection testlari | **Bajarildi** | `make failure-drill`, 5/5 |
| Backup restore amalda | **Bajarildi** | Drill stack: 17 108/17 108, RTO 6,5 daqiqa |
| Rollback rejasi sinovdan o'tgan | **Not verified** | `rollback:production` job bor; sinab ko'rilmagan |
| HELIOS self-monitoring | **Bajarildi** | `/system`, `/ready`; drill stack'da ko'rildi |
| Asosiy runbook'lar | **Bajarildi** | `operations.md` (restore drill, delivery semantics, sampling, gate siyosati), `failure-matrix.md` |

## 4. Lokal deploy (2026-10-20)

- Oldin: `make backup` → `/var/backups/helios/20261020T090612Z` (ClickHouse
  20,9 MB, PostgreSQL 2,2 MB), `make backup-verify` 65 jadvalda o'tdi.
- Image `helios:local` HEAD'dan qurildi; avvalgisi `helios:pre-20261020` deb
  saqlangan (rollback: shu tag'ni `helios:local` qilib `docker compose up -d`;
  migratsiya 017/018 eski binary bilan ham mos — ular faqat jadval va
  sozlama qo'shadi).
- Migratsiyalar 17 va 18 qo'llandi; span soni (132 427) va rollup soni
  o'zgarmadi. `/ready` ok, owner login, `/system`, `/applications`,
  `/transactions`, `/services`, `/errors`, `/anomalies` — 200.
- Deploy qilingan konsolda yana bitta xato topildi va tuzatildi (`6e79888`):
  self-metrics o'chiq bo'lganda `pipeline: null` System health sahifasini
  yiqitardi. Qayta deploy qilindi, telefon kengligida ham tekshirildi.

## 5. Qolgan risklar va qilinmagan ishlar

- **Production deploy qilinmagan.** Push va GitLab pipeline kerak (PAT).
  Migratsiya 017/018 production ClickHouse'da birinchi marta ishlaydi; ular
  ma'lumot o'chirmaydi, lekin oldin `make backup` + `backup-verify` tavsiya
  etiladi.
- **24–72 soatlik soak test, staging, ikki real API replika** — sinalmagan.
- **SDK qayta yuborishi** (boshqa batch shaklida) dedup qilinmaydi; faqat
  HELIOS'ning o'z WAL qayta yuborishi.
- **Ring buffer** (`HELIOS_RING_BUFFER_SIZE`) SIGKILL'da yo'qoladi — dizayn
  bo'yicha, hujjatda.
- **Ilova p95** ataylab yo'q (turli servislar percentile'i hech narsani
  bildirmaydi).
- **Multi-tenancy** (SaaS) — kerak emas deb qaror qilingan (`APM.md`).
- **Server yozgan jumlalar** (RCA sabablari, certainty reason) faqat ingliz
  tilida.
- `docs/change.md` va `docs/tizim.md` — foydalanuvchining kuzatilmagan
  fayllari, commit qilinmagan.
