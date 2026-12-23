# Nosozlik ssenariylari

Uch xil sinov bor va ular turli narsani isbotlaydi. Ularni qoʻshib “150 ta ssenariy sinalgan” deyish
notoʻgʻri boʻlardi.

| Qatlam | Soni | Nimani isbotlaydi | Nimani isbotlamaydi | Joyi |
|---|---|---|---|---|
| Xato xabarini tanish | 132 | Haqiqiy runtime yoki baza yozgan matndan toʻgʻri tur aniqlanadi | Nosozlik aniqlanishi va sabab topilishi | `internal/playbook/failure_messages_test.go` |
| Incident tergovi | 11 | Oʻlchovlardan toʻgʻri komponent topiladi (top-1 11/11) | Haqiqiy muhitdagi aniqlik (O6) | `internal/investigate/scenario_test.go` |
| HELIOSʼning oʻz chidamliligi | 14 | Collector, ClickHouse, PostgreSQL uzilganda yoʻqotish yoʻq | Staging, ikki replika | [../failure-matrix.md](../failure-matrix.md) |

## Tanish jadvali tarkibi

| Manba | Xabar | Manba | Xabar |
|---|---|---|---|
| Java | 22 | MySQL | 8 |
| Go | 16 | Ruby, PHP, Redis, MongoDB, gRPC | 3 tadan |
| Node.js | 14 | SQL Server, Linux | 2 tadan |
| Python | 13 | Rust, Elixir, Oracle, SQLite, CockroachDB, AWS | 1 tadan |
| PostgreSQL | 12 | boshqa (umumiy matnlar) | 11 |
| .NET | 11 | | |

Oxirgi blok notoʻgʻri signalni tekshiradi: ichida oʻxshash soʻz bor, lekin boshqa turdagi matnlar.

**Oldin va keyin:** jadvalning dastlabki 130 xabaridan 53 tasi toʻgʻri, 68 tasi tanilmagan, 9 tasi
notoʻgʻri edi. Hozir 132 tasi ham toʻgʻri. Qoidalar shu jadvalga qarab tuzatilgan, shuning uchun bu
yangi, koʻrilmagan xabarlardagi aniqlik emas.

## Oʻlchanmagan (§17)

Aniqlash precision va recall, aniqlash vaqti, tuzatish muvaffaqiyati ulushi va instrumentatsiya
yuklamasi. Buning uchun nosozlik haqiqatan kiritiladigan muhit kerak (O9).
