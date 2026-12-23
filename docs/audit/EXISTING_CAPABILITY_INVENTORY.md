# Mavjud imkoniyatlar

Baholar: **tayyor**, **yaxshilandi** (shu safar), **qisman**, **yoʻq**.

| Imkoniyat | Amalga oshirilgan joy | Baho | Yetishmaydigani | Tavsiya |
|---|---|---|---|---|
| OTLP trace/log/metrika/profil qabuli | `internal/otlp`, `internal/ingest` | tayyor | — | saqlash |
| Yoʻqotishsiz bufer | `internal/pipeline` (ring + WAL) | tayyor | haqiqiy toʻlgan diskda sinalmagan | drillʼga qoʻshish |
| Tail sampling | `internal/sampler` | tayyor, standart holatda oʻchiq | — | saqlash |
| Xizmatlar xaritasi | `internal/servicegraph` | tayyor | — | saqlash |
| Xato guruhlash va kod joyi | `internal/storage/clickhouse/errors.go`, `internal/source` | yaxshilandi (F5) | GitHub manbasi yoʻq | ehtiyoj boʻlsa |
| Xato turini tanish | `internal/playbook/errors.go` | yaxshilandi (F1, F2) | — | yangi xabarlarni jadvalga qoʻshish |
| Incident tergovi | `internal/causal`, `internal/investigate` | yaxshilandi (F6) | ball tarix bilan solishtirilmagan | O6 |
| Yechim (playbook) | `internal/playbook/rules.go` | yaxshilandi (F3) | 3-daraja avtomatik bajarish yoʻq | ataylab |
| Tuzatishni tekshirish | `internal/incident/recovery.go` | yaxshilandi (F4) | — | saqlash |
| Deploy xulosasi | `internal/deploywatch` | tayyor | — | saqlash |
| Alert, silence, navbatchilik | `internal/alerting`, `internal/notify` | tayyor | jim xizmat masalasi | O1 |
| Sintetik tekshiruv | `internal/synthetic` | yaxshilandi (F7) | sertifikat muddatiga alert yoʻq | O10 |
| SLO | — | olib tashlangan (2026-11-07) | `slo_events_*` hali ham yoziladi, oʻquvchisi yoʻq | O11 |
| Toʻyinish prognozi | `internal/causal/predict.go` | tayyor | alertda koʻrsatilmaydi (ataylab) | saqlash |
| DB tahlili | `internal/causal`, `/databases` | tayyor | haqiqiy EXPLAIN bajarilmaydi, buyruq beriladi | ataylab |
| Hostlar va konteynerlar | `deploy/agent` | tayyor | Docker va Linux | saqlash |
| RBAC, 2FA, audit, API kalit | `internal/auth` | tayyor | SSO yoʻq, 2FA siri ochiq saqlanadi | O2 |
| Backup va tekshiruvi | `scripts/backup*.sh` | tayyor | — | saqlash |
| eBPF kuzatuvi | — | yoʻq | — | O8 |
| Saqlash darajasida multi-tenancy | — | yoʻq | xizmat boʻyicha scoping bor | talab boʻlsa |
