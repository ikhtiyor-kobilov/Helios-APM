# HELIOS — implementation roadmap (docs/change.md bo'yicha)

Holat **2026-10-21** dagi tekshiruvga asoslangan. Belgilar: **COMPLETE** —
ishlaydi va tekshirilgan; **NEEDS IMPROVEMENT** — bor, lekin to'liq emas;
**MISSING** — yo'q; **BLOCKED** — tashqi narsa (credential, infra) kerak;
**N/A** — ataylab qilinmagan, sababi yozilgan.

Telemetriya darajalari (§17): *real* — haqiqiy servis telemetriyasi bilan;
*local* — lokal stack'da `practice/` lab'lari va `/opt/demo-services` bilan
tekshirilgan; demo/simulyatsiya rejimi **yo'q** (2026-10-16 qarori: soxta
ma'lumot yaratilmaydi).

Oldingi batafsil audit: `docs/audit/2026-10-20-baseline.md`,
`docs/audit/2026-10-20-readiness.md`. Tizim tavsifi: `docs/tizim.md`.

## Tekshiruv buyruqlari

| Buyruq | Nima tekshiradi |
|---|---|
| `make check` | gofmt, vet, deadcode, Go testlari |
| `make console-check` | tsc, knip, vitest |
| `make e2e` | haqiqiy Chromium'da: login, 13 ta sahifa, trace, incident dalillari, sign out |
| `make failure-drill` | ClickHouse/Postgres/collector o'ldirilganda nima saqlanadi |
| `make backup-verify` | backup'ni vaqtinchalik bazaga tiklab, qatorlarni solishtiradi |

## Checklist

### P0 — kritik

| Talab | Holat | Dalil |
|---|---|---|
| Production build | COMPLETE | `make image` 2026-10-21 da o'tdi, lokal deploy `/ready` ok |
| Login/logout, server-side session | COMPLETE | `internal/auth`, `make e2e` (sign out → `/auth/me` 401) |
| Authorization barcha route'larda | COMPLETE | `TestOpenAPI_*`: 113 route, anonim 401, viewer 403 |
| Ma'lumot sizishi (secret redaction) | COMPLETE | ingest redaction + fuzz (`internal/otlp`) |
| Destruktiv migratsiya xavfi | COMPLETE | 017/018 faqat qo'shadi; purge — interlock bilan (`docs/operations.md`) |
| Login sahifasida debug log | COMPLETE (2026-10-21 tuzatildi) | `679a6db`: `console.error('DBG …')` olib tashlandi |

### Frontend (faza 2, 11)

| Talab | Holat | Dalil |
|---|---|---|
| Design tokenlar, qorong'i/yorug' mavzu | COMPLETE | `styles/tokens.css`, tun/kun mavzusi |
| Shell: sidebar, top bar, breadcrumbs, vaqt oralig'i, qidiruv, account menu | COMPLETE | `shell/` testlari |
| Organization selector | N/A | bitta tashkilot (multi-tenancy qilinmagan, pastda) |
| Overview, Service Map, Services, Traces, Metrics, Logs, Incidents, RCA, Integrations (Setup), Teams, Settings/RBAC | COMPLETE | `make e2e` har birini ochadi: xato holati yo'q, 5xx yo'q, exception yo'q |
| Loading/empty/error holatlari | COMPLETE | sahifa testlari |
| Katta jadval/waterfall virtualizatsiyasi | NEEDS IMPROVEMENT | waterfall: 300 dan ortiq qatorda faqat ekrandagilari chiziladi (`trace/rowWindow.ts`, 2026-10-28); jadvallar sahifalangan (50 qator), virtualizatsiya yo'q |
| Ekran o'quvchi bilan accessibility | NEEDS IMPROVEMENT | semantik belgilash bor; ekran o'quvchi bilan sinalmagan |
| Login WebGL: fallback, reduced-motion, context loss, DPR, dispose | COMPLETE | `login-graph/` — CSS "still" rasm, `webglcontextlost` → still, sekin qurilmada DPR pasayadi |
| Demo rejim | N/A | foydalanuvchi qarori: soxta/statik ma'lumot yo'q |

### Auth va xavfsizlik (faza 3, 12)

| Talab | Holat | Dalil |
|---|---|---|
| Parol hash, cookie (HttpOnly, SameSite, Secure sozlanadi), CSRF, idle/absolute muddat | COMPLETE | `internal/auth/session.go`, `service.go` |
| Login rate limit va account lockout | COMPLETE | `loginRateLimit` + lockout |
| Parolni tiklash | COMPLETE (admin modeli) | admin tiklashi, `make reset-password`; email orqali o'zi tiklash yo'q — ataylab (taklif asosidagi akkauntlar) |
| SSO | N/A | `APM.md` — qurilmagan; kerak bo'lsa OIDC alohida ish |
| Audit hodisalari | COMPLETE | `/admin/audit` |
| Secure headers, CORS ruxsat ro'yxati | COMPLETE | `internal/api/server.go` |
| Dependency skan | COMPLETE (lokal) | govulncheck, gitleaks, npm audit, SBOM CI'da sozlangan |

### Backend, pipeline, graph (faza 4–7)

| Talab | Holat | Dalil |
|---|---|---|
| OTLP ingest: traces, metrics, logs, resource atributlari | COMPLETE (local) | collector + `practice/` lab'lari |
| Ingest himoyasi (API key, limitlar, noto'g'ri ma'lumotni rad etish) | COMPLETE | fuzz testlari, `ingest:write` |
| ClickHouse (telemetriya) + PostgreSQL (konfiguratsiya), retention | COMPLETE | `docs/operations.md` Retention |
| Query budget, sahifalash | COMPLETE | `422 query_budget`, real CH testi |
| Live yangilanish (SSE), stale holat | COMPLETE | `hooks/useEventStream`, top bar'da oxirgi yangilanish |
| Service graph: tugun/edge RED, inferred edge belgilangan | COMPLETE | `internal/servicegraph` |
| Map: zoom/pan/fit, filtrlar, overlay, WebGL | COMPLETE | `ServiceMap.test.tsx`, e2e |
| Percentile'lar o'rtachalanmaydi | COMPLETE | ilova p95 ataylab yo'q |
| Traces: qidiruv, ID, waterfall, xato span, log bog'lanishi | COMPLETE | `TraceDetail`; e2e'da trace bo'lmasa SKIP deydi |

### Incident, RCA, alerting (faza 8–9)

| Talab | Holat | Dalil |
|---|---|---|
| Incident lifecycle (ack, assign, resolve, timeline, postmortem) | COMPLETE | `Incidents.test.tsx`, `internal/incident` |
| Incident → servis dalili | COMPLETE (2026-10-21 tuzatildi) | `efaffc5`: sarlavhadagi servis endi havola; e2e buni tekshiradi |
| RCA: ranjirlangan gipotezalar, certainty, "aniqlab bo'lmadi" holati | COMPLETE | `TestAccuracy_*` top-1 11/11; insufficient holati |
| Causal yo'l map'da | COMPLETE | `incident/FocusMap.tsx` |
| Alerting: dedup, guruhlash, retry, silence, tarix | COMPLETE | `internal/alerting`, `internal/notify/dispatcher.go` |
| Email/Telegram/Slack/webhook yetkazish | BLOCKED (real) | kod bor; haqiqiy SMTP/bot token production'da sozlanishi kerak |

### Multi-tenancy (faza 10)

| Talab | Holat | Dalil |
|---|---|---|
| Rollar: owner/admin/member/viewer, backend'da tekshiriladi | COMPLETE | `internal/auth/rbac.go` |
| Servis scoping (team) | COMPLETE | `scope_test.go` |
| Tashkilotlar orasida izolyatsiya | N/A | bitta tashkilot uchun o'rnatma (`docs/tizim.md` §10) |

### Test, CI/CD, operatsiya (faza 12–14)

| Talab | Holat | Dalil |
|---|---|---|
| Unit/integration testlar | COMPLETE | Go paketlari, 1000+ konsol testi |
| E2E testlar | COMPLETE (2026-10-21) | `make e2e`: 17 PASS, 1 SKIP (trace yo'q), 0 FAIL; `--write` incident yaratish/yopish — faqat tashlab yuboriladigan stack'da |
| Failure injection | COMPLETE | `make failure-drill` 5/5 |
| Backup/restore | COMPLETE | drill: 17 108/17 108, RTO 6,5 daqiqa |
| Rollback | COMPLETE (lokal) | 2026-10-21: `helios:pre-20261021` ga qaytish 31 s da `/ready`, yana oldinga 29 s |
| HELIOS self-monitoring | COMPLETE | `/system`, `/ready`, Admin → System health |
| CI pipeline amalda | BLOCKED | GitLab pipeline hali ishlamagan — runner va PAT kerak |
| Staging | BLOCKED | staging muhit yo'q |
| Production deploy | BLOCKED | egasining ruxsati va GitLab pipeline kerak; avval `make backup` + `backup-verify` |
| 24–72 soatlik soak, yangi load test | PARTIAL | `make soak` bor; 2026-11-27 3 soat 350 span/s: yo'qotish 0, leak belgisi yo'q (`docs/failure-matrix.md`); 24 soat host kutadi |

### Hujjatlar (faza 15)

| Talab | Holat | Joyi |
|---|---|---|
| Umumiy, arxitektura, o'rnatish, konfiguratsiya | COMPLETE | `README.md`, `docs/tizim.md`, `docs/operations.md` |
| API | COMPLETE | `docs/api.md`, `docs/openapi.json` |
| Instrumentatsiya, collector, namuna servislar | COMPLETE | `docs/ulanish/`, `practice/` |
| Muammolarni hal qilish, backup, xavfsizlik | COMPLETE | `docs/operations.md`, `docs/failure-matrix.md` |

## Keyingi qadam

1. Production deploy: GitLab pipeline'ni ishga tushirish (PAT/runner), oldin
   `make backup` + `make backup-verify`, keyin `make e2e E2E_BASE=<prod console>`.
2. Soak test (24 soat) `scripts/lib/otlp-load.py` bilan, `/system` ni kuzatib.
3. Jadval virtualizatsiyasi — faqat haqiqiy hajmda sekinlik o'lchansa.
