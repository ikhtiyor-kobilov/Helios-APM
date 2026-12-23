# Xavfsizlik

## Bor va tekshirilgan

| Nazorat | Joyi | Tekshiruv |
|---|---|---|
| Har route oʻz ruxsatini soʻraydi | `internal/api` | `TestEveryProtectedRouteRefusesWhoMayNotCallIt` |
| Scoping yozishda ham | `alert_routes.go`, `synthetic_routes.go` | `write_scope_test.go` |
| Argon2id, login limiti, 2FA, CSRF | `internal/auth` | paket testlari |
| Sirlar qabul paytida oʻchiriladi | `causal.SensitiveKey`, `RedactText` | fuzz va unit |
| Kod oʻqishda yoʻldan chiqish yoʻq | `internal/source` (`os.OpenRoot`) | `TestNameCannotLeaveTheRoot` |
| Link-local manzillar soʻralmaydi | `synthetic.refuseLinkLocal` | paket testlari |
| Konteyner cheklovlari | `docker-compose.yml` | F8 |
| Zaif bogʻliqliklar | `govulncheck`, `npm audit` | 2026-12-23: chaqiriladigan zaiflik 0; npm 0 |
| Git tarixida sir | `make secrets-scan` | CIʼda har pushda |

## Tahdid modeli

| Chegara | Hujumchi | Himoya | Qoldiq xavf |
|---|---|---|---|
| OTLP qabul | tarmoqdagi har kim | hajm chegarasi, kvota, ixtiyoriy kalit | kalit standart holatda majburiy emas (O4) |
| Telemetriya matni | ingest kaliti bor kishi | konsol matnni HTML sifatida chiqarmaydi, CSP | — |
| `service.version` → git ref | ingest kaliti bor kishi | faqat oddiy belgilar, URL kodlash | shu loyihadagi boshqa refʼni oʻqish mumkin |
| Sintetik URL | editor | faqat GET/HEAD, link-local taqiqlangan | ichki tarmoq manzillarini soʻray oladi: tekshiruvning vazifasi shu |
| Agent boshqaruvi (OpAMP) | tarmoq | kalit, faqat ruxsat berilgan sozlamalar | — |
| Baza nusxasi | backupʼni olgan kishi | fayl ruxsatlari | sirlar ochiq (O2) |
| Tuzatish dvigateli | — | buyruq bajarilmaydi | — |

Ochiq topilmalar: O2, O3, O4, O7.
