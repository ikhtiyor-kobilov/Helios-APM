# Oʻzgarishlar, 2026-12-23

## Nima bor edi

Qabul, saqlash, RCA, playbook, alert, incident, deploy xulosasi, RBAC, backup va oʻz-oʻzini kuzatish
bor edi. Hech biri qayta yozilmadi: [EXISTING_CAPABILITY_INVENTORY.md](EXISTING_CAPABILITY_INVENTORY.md).

## Nima yaxshilandi

| Topilma | Oʻzgarish |
|---|---|
| F1, F2 | Xato turlari 18 tadan 30 taga yetdi; `ModuleNotFoundError` endi DNS xatosi deyilmaydi |
| F3 | Har tuzatish qadamida xavf; oʻrta va yuqori xavflida ehtiyot chorasi va bekor qilish; har playbookda tekshirish usuli |
| F5 | Kod xato chiqqan relizdan oʻqiladi yoki solishtirilmagani aytiladi |
| F6 | Ball: tasdiqlaydi, qarshi, oʻlchanmagan |
| F8 | collector, api, migrate: read-only, capabilityʼsiz |
| F9, F10 | Tarjima qilinmagan gaplar; eskirgan SLO hujjatlari |

## Nima yangi

| Topilma | Qoʻshilgan |
|---|---|
| F4 | `GET /api/v1/incidents/{id}/recovery` va “Tuzatish ish berdimi” paneli |
| F7 | `cert_expires_at`, migratsiya 044 |

Olib tashlangan funksiya yoʻq. Yangi bogʻliqlik yoʻq.

## Yurgizilgan tekshiruvlar

| Tekshiruv | Natija |
|---|---|
| `gofmt`, `go vet`, `deadcode` | toza |
| Go testlari (`-race`siz: bu hostda cgo yoʻq) | 40 paket oʻtdi |
| Integratsiya: pipeline, ClickHouse, PostgreSQL (vaqtinchalik bazalar) | oʻtdi |
| Konsol: `tsc`, `knip`, vitest | 1 649 test: toʻliq yurishda 2 tasi yangiliklar tartibi sabab yiqildi, tuzatilgach ularning toʻplami qayta oʻtdi |
| Skript testlari | oʻtdi |
| `govulncheck` | chaqiriladigan zaiflik 0 |
| `npm audit` | 0 |
| `make secrets-scan` | 1 800 commit, sir topilmadi |
| `make failure-drill` | 5 ssenariyning hammasi |
| `make backup`, `make backup-verify` | 70 jadval mos |
| `make e2e -- --write` (vaqtinchalik stack) | hammasi oʻtdi, bittasi oʻtkazib yuborildi (roʻyxatda trace yoʻq edi) |
| Tiklanish tekshiruvi (vaqtinchalik stack) | tiklandi, tiklanmadi, trafik kam — uchalasi toʻgʻri |

Yurgizilmagan: benchmark, 24 soatlik soak, `-race`.

## Qaysi talablar bajarilgan

Yoʻqotishsiz qabul, uzilishdan tiklanish, tekshirilgan backup, har routeʼda ruxsat, chegaralangan
navbatlar, konteyner cheklovlari. Bajarilmagani va qolgan xavflar:
[PRODUCTION_RISK_ASSESSMENT.md](PRODUCTION_RISK_ASSESSMENT.md), “Ochiq” boʻlimi.
