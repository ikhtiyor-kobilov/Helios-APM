# Oxirgi commitlar tahlili

`73239f02` dan `8fdc1a71` gacha va ulardan oldingi ikki xavfsizlik commiti koʻrib chiqildi.

| Commit | Nima oʻzgardi | Test | Migratsiya | Xulosa |
|---|---|---|---|---|
| `f441f6d4` | Scoping bor foydalanuvchi faqat oʻz xizmatlarini oʻzgartiradi; API kalit sessiya yopmaydi | `write_scope_test.go` | yoʻq | Haqiqiy ruxsat xatosi yopilgan |
| `10edd9cb` | Sintetik qoida faqat koʻrish mumkin boʻlgan tekshiruvga ulanadi | `synthetic_routes_test.go` | yoʻq | Haqiqiy ruxsat xatosi yopilgan |
| `73239f02` | Traceʼda SQL oʻz qiymatlari bilan | `statement.test.ts` | yoʻq | Parametr yigʻish standart holatda oʻchiq; yoqilsa shaxsiy maʼlumot traceʼga tushadi |
| `21e844f5` | Alert: nima, qayerda, nega, nima qilish | `evidence_test.go` va boshqalar | 043 | Kengaytiruvchi cheklov, orqaga mos |
| `01f2f94d` | Alert matni gaplar bilan | `message_test.go` | yoʻq | Xulqi oʻzgarmagan |
| `d7ceaf05` | Telegram koʻrinishi; `.env` nusxalari `.gitignore`da | `notify_test.go` | yoʻq | Xavfsiz |
| `8fdc1a71` | Maslahat faqat dalildan; oʻlchab boʻlmagan yakun “tiklandi” deyilmaydi | `advice_test.go`, `recovery_test.go` | yoʻq | Toʻgʻri, lekin xabar tuzatilgan, incident esa baribir yopiladi (O1) |

## Topilgan nomuvofiqliklar

- `8fdc1a71` playbook maslahatlariga tayanadi, u esa 130 ta haqiqiy xabardan 53 tasini toʻgʻri tanir
  edi. Shuning uchun F1 va F2 birinchi boʻlib tuzatildi.
- Dublikat funksiya yoki parallel yechim kiritilmagan, orqaga qaytarish kerak boʻlgan commit yoʻq.
