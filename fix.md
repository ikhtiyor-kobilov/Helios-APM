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
- **AppDynamics kabi.** Application yoki node bosilganda o'sha application va
  unga bog'langan transaction'lar, loglar, trace'lar va boshqalar ko'rinishi kerak.

## 2. Hamma narsa bitta sahifada, scroll qilish kerak — tuzatildi (a116965)

*Aytildi: 2026-10-22.*

- **Hozir:** HELIOS'da hamma narsa bitta section'ga tiqilgan, user hammasini
  ko'rish uchun scroll qilishi kerak.
- **AppDynamics kabi:** har bir narsa alohida section'da, bitta oynada
  ko'rsatiladi, user ortiqcha scroll qilmaydi. HELIOS ham shunday bo'lsin.

---

# HELIOS'ning o'z xatolari (2026-11-07)

`practice/13-bugshop` lokal stack'da (`2b66f27`) ko'rilgan. Tuzatilganlari ro'yxatdan
olib tashlanadi: tarix `git log`da.

## 9. Xatolar ro'yxatida alomat sababdan yuqorida — ochiq

- **Helios ko'rsatdi:** birinchi qator xabarsiz `gateway GET` (679). `WRONGTYPE`
  (335) undan keyin keladi.
- **Oqibat:** bitta nosozlik `gateway`, `orders` endpoint va `HGETALL` bo'lib alohida
  sanaladi, eng foydasiz qator birinchi turadi.
- **Kerak:** bitta trace zanjiridagi xatolarni bog'lash, eng chuqur xabarli xatoni
  birinchi ko'rsatish.
- **Joyi:** `web/console/src/routes/Errors.tsx:65`, `GET /api/v1/errors`.

## 11. Route'siz transaction haqida ogohlantirish yo'q — ochiq

- **Helios ko'rsatdi:** `gateway` transaction'lari faqat `GET` va `POST`, hotspot
  "request GET on gateway" deydi. Endpoint'lar aralashib ketgan, `/api/search`ni
  ajratib bo'lmaydi.
- **Sabab:** Node instrumentation route bermaydi. Bu ilovadagi kamchilik, lekin
  Helios uni jim qabul qiladi.
- **Kerak:** route yo'qligini ko'rsatish va qanday tuzatishni aytish.

