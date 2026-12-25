# Yechim dvigateli

`internal/playbook` — aniq qoidalar toʻplami: bir xil dalil doim bir xil maslahat beradi, matnni
model toʻqimaydi. 17 ta playbook (oʻlchovlar boʻyicha) va xato matnidan 30 tur.

| §9 talabi | Holati |
|---|---|
| Nima boʻldi, nega, dalil | bor |
| Hozir nima qilish / butunlay tuzatish | bor, qadamlar tartiblangan |
| Kod joyi | bor, reliz kodidan (F5); topilmasa oʻylab topilmaydi |
| Xavf, yon taʼsir, orqaga yoʻl | qoʻshildi (F3) |
| Tuzalganini qanday bilish | qoʻshildi: har playbookda `verify` |
| Natijani oʻlchash | qoʻshildi (F4): tiklandi / tiklanmadi / trafik kam |
| Tayyor SQL yoki konfiguratsiya | qisman: `EXPLAIN` buyrugʻi va sozlama nomlari |
| 3-daraja: avtomatik bajarish | **ataylab yoʻq** |

SIRIUS hech qanday buyruqni oʻzi bajarmaydi. Avtomatik bajarish uchun ruxsat, tasdiqlash, izolyatsiya
va bekor qilish kerak. Ular boʻlmasa, bu imkoniyat foydadan koʻra xavf keltiradi.

## Tuzatish tekshiruvining aniqligi

Taqqoslash `model.CompareReleases` bilan: har tomonda kamida 30 soʻrov kerak, kam boʻlsa “maʼlum emas”
deyiladi. Oʻzgargan trafik tarkibi (masalan kechasi) taqqoslashga taʼsir qilishi mumkin: soat faqat
incidentdan oldingi soat bilan solishtiriladi, oʻtgan haftaning shu soati bilan emas.
