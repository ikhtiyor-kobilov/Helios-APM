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
| Baza nusxasi | backupʼni olgan kishi | fayl ruxsatlari, `SIRIUS_SECRETS_KEY` | kalit berilmasa sirlar ochiq |
| Tuzatish dvigateli | — | buyruq bajarilmaydi | — |

## OWASP Top 10 (2026-12-25)

Usul: kod koʻrigi, `gosec`, `semgrep`, `govulncheck`, `npm audit`, Trivy, `gitleaks` va ishlab turgan stackʼga 16 700 ta soʻrov (101 route, inyeksiya koʻrinishidagi qiymatlar; 5xx chiqmadi).

| Toifa | Topildi | Holati |
|---|---|---|
| A01 Ruxsat | Jamoaga cheklangan akkaunt boshqa xizmat nomlarini incident tahlili, alert sababi, trace boshi, xato tranzaksiyasi, `setup/status` va jamoalar roʻyxatida koʻrardi | tuzatildi, `TestScope_*`, `TestIncidentInvestigation_IsComputedAgainWithinTheScope` |
| A02 Kriptografiya | 2FA siri va kanal tokenlari bazada ochiq (O2) | tuzatildi, kalit berilganda |
| A03 Inyeksiya | Topilmadi: soʻrovlar parametrli; NUL belgili qiymat 500 berardi | tuzatildi |
| A04 Dizayn | Kanal testi SMTP parolini boshqa hostga yuborishi mumkin edi | tuzatildi |
| A05 Sozlama | Helm podʼlari cheklovsiz ishlardi; birinchi parol (O3) | tuzatildi; O3 yumshatildi |
| A06 Eski komponent | npm (faqat ishlab chiqish) 18 ta, base imageʼlar | tuzatildi; ClickHouse O12 |
| A07 Autentifikatsiya | 2FA kodini bir vaqtda ikki marta ishlatish mumkin edi | tuzatildi |
| A08 Yaxlitlik | CIʼda image tekshiruvi va SBOM yoʻq edi (O7) | qisman |
| A09 Log | Taklif tokeni API va nginx logiga yozilardi | tuzatildi |
| A10 SSRF | Webhook va SMTP link-local manzilga ulana olardi | tuzatildi |

Ochiq topilmalar: O4, O7 (digest va imzo), O12.
