# Unumdorlik va sigʻim

Raqamlar [../operations.md](../operations.md) dagi oʻlchovlardan. Shu safar yangi yuklama testi
**oʻtkazilmadi**: oʻzgarishlar qabul yoʻliga (collector) tegmaydi.

| Yuklama (2026-09-30) | Qabul | Yoʻqotish | collector | ClickHouse | OTLP p50 / p99 |
|---|---|---|---|---|---|
| 350 span/s + 150 log/s | hammasi | 0 | 0,35 yadro | 0,66 yadro | 73 / 276 ms |
| 2 100 span/s + 900 log/s | hammasi | 0 | 0,71 yadro | 0,73 yadro | 65 / 228 ms |
| 4 100 span/s + 1 750 log/s | hammasi | 0 | 1,27 yadro | 1,46 yadro | 156 ms / 2,3 s |

Chegara: ~4 000 span/s dan keyin collector yadrolari toʻyinadi, maʼlumot yoʻqolmaydi, lekin kechikish
oʻsadi. Undan ortigʻi uchun `HELIOS_SAMPLING_ENABLED`.

## Shu safargi oʻzgarishlarning narxi

| Oʻzgarish | Narxi |
|---|---|
| `/incidents/{id}/recovery` | incident ochiq turganda daqiqada bir marta, ikki rollup oʻqish; tuzatilmagan incidentda bazaga murojaat yoʻq |
| Xatolar roʻyxatida `service_version` | bitta qoʻshimcha `argMax` ustuni; alohida oʻlchanmagan |
| Xato matnini tanish | bir necha oʻnlab satr qidiruvi; alohida oʻlchanmagan |
| Sertifikat muddati | qoʻshimcha soʻrovsiz, mavjud ulanishdan |

## Chegaralangan resurslar

Ring bufer, WAL hajmi, soʻrov hajmi (16 MiB), oʻqish byudjeti (2 mlrd qator), sintetik tekshiruvlar
(8 parallel), tergov (bir tickda 10 ta). Chegarasiz navbat topilmadi.

## Isbotlanmagan

24 soatlik yuklama, ikki API replika va yuqori kardinallik (O5).
