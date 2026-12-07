# fix.md — practice davomida aytilgan muammolar

Foydalanuvchi aytgan muammolar shu yerga yoziladi. "code yozib to'g'rila"
deyilganda hammasi birdaniga tuzatiladi.

Holat: `ochiq` · `tuzatildi (<commit>)`

---

## 1. Applications menyusi va application ichidagi ko'rinish — tuzatildi (a116965)

*Aytildi: 2026-10-21, lab 02 paytida.*

- **Applications menyusini qayta bosish.** Menyudan bitta application tanlangandan
  keyin Applications'ni yana bossa, barcha application'lar ro'yxati ochilishi
  kerak. Hozir umumiy ro'yxat chiqmayapti.
- **Hamma narsa tanlangan application ichida bo'lsin.** Service map, business
  transactions va boshqa bo'limlar faqat tanlangan application ichida
  ko'rinishi kerak, umumiy menyuda emas.
- **klassik APM kabi.** Application yoki node bosilganda o'sha application va
  unga bog'langan transaction'lar, loglar, trace'lar va boshqalar ko'rinishi kerak.

## 2. Hamma narsa bitta sahifada, scroll qilish kerak — tuzatildi (a116965)

*Aytildi: 2026-10-22.*

- **Hozir:** HELIOS'da hamma narsa bitta section'ga tiqilgan, user hammasini
  ko'rish uchun scroll qilishi kerak.
- **klassik APM kabi:** har bir narsa alohida section'da, bitta oynada
  ko'rsatiladi, user ortiqcha scroll qilmaydi. HELIOS ham shunday bo'lsin.

---

# HELIOS'ning o'z xatolari (2026-11-07)

`practice/13-bugshop` lokal stack'da (`2b66f27`) ko'rilgan. Tuzatilganlari ro'yxatdan
olib tashlanadi: tarix `git log`da.

## 3. Service map: Requests share'dagi kind'lar bosilmayapti — tuzatildi (00aae77)

*Aytildi: 2026-12-04.*

- **Hozir:** Service map dashboard'ida, kind bo'yicha requests share tabida
  slow, very slow, stalled, 4xx, 5xx bosilganda hech narsa bo'lmayapti.
- **Oldin:** har biri bosiladigan edi. Bosilganda o'z filtri bo'yicha xatolarni
  ko'rsatardi. Shunday qaytsin.

## 4. Traces qidiruvi faqat `key=value` bilan ishlaydi, bu murakkab — tuzatildi (19ae471)

*Aytildi: 2026-12-07, bugshop 1-bug paytida.*

- **Hozir:** Span atributi maydoniga aniq `db.statement=SET ? ?` yozish kerak, kalit nomini bilmagan odam hech narsa topa olmaydi.
- **Kerak:** bir-ikki so'z yozilsa natija chiqsin. Endi bitta "Qidiruv" maydoni: so'zlar span nomi, endpoint, SQL/Redis statement, xato matni va atribut qiymatlaridan (katta-kichik harf farqsiz) qidiriladi; `key=value` aniq filtr sifatida qoladi.
