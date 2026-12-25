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
- **Klassik APM kabi.** Application yoki node bosilganda o'sha application va
  unga bog'langan transaction'lar, loglar, trace'lar va boshqalar ko'rinishi kerak.

## 2. Hamma narsa bitta sahifada, scroll qilish kerak — tuzatildi (a116965)

*Aytildi: 2026-10-22.*

- **Hozir:** SIRIUS'da hamma narsa bitta section'ga tiqilgan, user hammasini
  ko'rish uchun scroll qilishi kerak.
- **Klassik APM kabi:** har bir narsa alohida section'da, bitta oynada
  ko'rsatiladi, user ortiqcha scroll qilmaydi. SIRIUS ham shunday bo'lsin.

---

# SIRIUS'ning o'z xatolari (2026-11-07)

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

## 5. Pastki o'ng burchakdagi bildirishnomalar o'zi yo'qolmaydi — tuzatildi (2d14bfc8)

*Aytildi: 2026-12-11.*

- **Hozir:** biror narsa o'zgartirilganda chiqadigan bildirishnoma ✕ bosilmaguncha yo'qolmaydi; 10–15 tasi chiqsa, hammasini bittadan yopish kerak.
- **Kerak:** o'zi yo'qolsin va hammasini birdan yopish mumkin bo'lsin. Endi: muvaffaqiyat 5 s, xato 10 s da yo'qoladi (sichqoncha ustida yoki fokusda bo'lsa kutadi), bir xil xabar "×n" bo'lib bittaga birlashadi, 2 tadan ko'p bo'lsa "Hammasini yopish" tugmasi chiqadi. Sabab: yangi bildirishnoma kelganda boshqalarining taymeri qaytadan boshlanardi.

## 6. SIRIUS sekin, osilib qoladi, servis loglari ba'zan chiqmaydi — tuzatildi (656f78ea)

*Aytildi: 2026-12-11, 14-bugshop-java paytida.*

- **Hozir:** konsol osiladi, servis ichidagi loglar sekin ochiladi yoki umuman chiqmaydi.
- **Sabab:** sirius-api 192 MiB limitning 185 MiB'ida turdi; Go GC limitni bilmagani uchun (`GOMEMLIMIT` yo'q) tinmay aylanib CPU yedi. Ustiga host yuklamasi (load ~25, 4 vCPU) ClickHouse so'rovlarini ham sekinlashtirdi.
- **Tuzatildi:** API limiti 384M, `GOMEMLIMIT=320MiB` (compose orqali). Host yuklamasi bugshop-java'dan, u alohida.

## 7. Bo'sh oynada scorecard «p95 106752d» ko'rsatadi — tuzatildi

*Topildi: 2026-12-12, time-travel tekshiruvida (420px skrinshot).*

- **Hozir:** so'rovi yo'q oynada «Javob vaqti 0, p95 106752d» chiqadi.
- **Sabab:** bo'sh oynada ClickHouse `quantiles` NaN qaytaradi; Go'da `uint64(NaN)` amd64'da 2⁶³ ns ≈ 292 yil. `requests.go` NaN'ni tekshirmasdi, umumiy `quantilesFrom` esa faqat manfiyni tekshirardi.
- **Tuzatildi:** `quantilesFrom` NaN/Inf'ni 0 deb o'qiydi va `requests.go` ham undan foydalanadi (ildiz bitta joyda). Konsol so'rov bo'lmasa p95 hintini ko'rsatmaydi.

## 8. Tungi logotip oyga o'xshamaydi — tuzatildi

*Aytildi: 2026-12-21, tunda.*

- **Hozir:** SIRIUS yonidagi belgi chetidan tishlangan doiracha bo'lib ko'rinadi.
- **Sabab:** BrandMark tunda oyning haqiqiy fazasini chizardi; to'lin oyga yaqin (24-dekabr) "tishlash" diskdan chetga chiqib, 17px'da shunchaki dog' qolardi.
- **Tuzatildi:** har doim `favicon-night.svg`dagi kabi qat'iy yarim oy chiziladi. Console qayta yig'ildi va brauzerda tekshirildi.

## 9. Qoida o'chirilsa, uning incident'i abadiy ochiq qoladi — tuzatildi

*Topildi: 2026-12-21, alerting tahlilida.*

- **Hozir:** #12, #16 (oktabrdan) va #70, #71 (3-dekabrdan) ochiq turibdi, lekin ularning alerti yo'q.
- **Sabab:** qoida o'chirilganda (qo'lda yoki servis purge'da) `alert_state` cascade bilan o'chadi, incident esa `alert_rule_id = NULL` bo'lib qoladi — uni yopadigan `Recovered` endi hech qachon chaqirilmaydi.
- **Tuzatildi:** evaluator har tick'da alerti yo'qolgan ochiq incident'larni "qoida o'chirildi" sababi bilan yopadi (o'chirish yo'li qaysi bo'lishidan qat'i nazar).

## 9. Kunduzgi mavzuda logo oy bo'lib turadi — tuzatildi

*Aytildi: 2026-12-21, tunda.*

- **Hozir:** «Kunduzgi» mavzu tanlangan, lekin SIRIUS yonida oy turibdi.
- **Sabab:** BrandMark faqat soatga qarardi, tanlangan mavzuga emas: tunda kunduzgi mavzuda ham oy chizilardi.
- **Tuzatildi:** mavzu qo'lda tanlangan bo'lsa (kunduzgi/tungi), logo va tab ikonkasi unga bo'ysunadi; «Avto» va kirish sahifasi avvalgidek vaqtga qarab o'zgaradi. Console qayta yig'ildi.

## 10. Service map'da yonib-o'chayotgan servis atrofida kvadrat ramka — tuzatildi

*Aytildi: 2026-12-21.*

- **Hozir:** muammoli servisning halosi yonib-o'chganda uning atrofida xira, lekin sezilarli to'rtburchak ramka ham yonib-o'chadi.
- **Sabab:** har bir doira kvadrat ichida chiziladi (radius + 16px). Halo `exp(-d/8)` bilan so'nadi va kvadrat chetida hali ~13% kuchda bo'ladi, shu chetda keskin kesiladi. Soya ham xuddi shunday kesilardi.
- **Tuzatildi:** halo va soya kvadrat ichidagi aylana chetiga yetguncha nolga tushadi (`glscene.ts`, `inQuad`), shuning uchun kvadratning chetlari ko'rinmaydi.

## 11. Deploy xabari Telegram'ga ketadi, lekin yuborilganlar tarixida yo'q — tuzatildi

*Topildi: 2026-12-23, alert xabarlarini qayta yozishda.*

- **Hozir:** deploy yomonlashtirgani haqidagi xabar tarixga yozilmaydi; PagerDuty va Opsgenie kanalini esa saqlab bo'lmaydi.
- **Sabab:** `notification_deliveries` va `notification_channels` dagi CHECK bu turlarni bilmaydi.
- **Tuzatildi:** 043-migratsiya uchalasini ro'yxatga qo'shdi.

## 12. "Oldin / keyin"da so'rovlar soni ikki xil birlikda — tuzatildi

*Aytildi: 2026-12-23, bugshop mashg'ulotida.*

- **Hozir:** «55/daq» yonida «1,51/s» turibdi: +65% o'sish kamayishga o'xshaydi.
- **Sabab:** har bir raqam o'z birligini o'zi tanlardi.
- **Tuzatildi:** ikkalasi sekinrog'ining birligida yoziladi (55/daq → 91/daq).

## 13. Relizning oldingi versiyasi noto'g'ri — tuzatildi

*Topildi: 2026-12-23, storefront 1.0.2 relizida.*

- **Hozir:** 1.0.1 dan keyin chiqqan 1.0.2 «1.0.0 → 1.0.2» deb yozilgan.
- **Sabab:** oldingi versiya deb oxirgi soatda eng ko'p so'rov olgani tanlanardi, oxirgi ishlagani emas.
- **Tuzatildi:** oxirgi ishlagan versiya olinadi; ikkitasi yonma-yon ishlagan bo'lsa, ko'proq so'rov olgani. Avval yozilgan reliz qatorlari o'zgarmaydi.

## 14. Kuzatuvchi bosib bo'lmaydigan tugmalarni ko'radi — tuzatildi

*Topildi: 2026-12-25, to'liq tekshiruvda.*

- **Hozir:** kuzatuvchi roli jamoa, siyosat, qoida, kanal va sintetik tekshiruv sahifalarida "Saqlash" va "O'chirish"ni ko'radi, bossa ruxsat xatosi chiqadi.
- **Sabab:** tugmalar ruxsatga qaramasdan chizilardi.
- **Tuzatildi:** yozish ruxsati bo'lmasa forma va tugmalar chiqmaydi, o'rnida "faqat o'qish" izohi turadi.

## 15. Jamoa a'zosi boshqa jamoaning xizmatlari nomini ko'radi — tuzatildi

*Topildi: 2026-12-25, to'liq tekshiruvda.*

- **Hozir:** faqat `orders`ga ruxsati bor odam insident tahlilida `gateway` va `payments`ni ko'radi.
- **Sabab:** tahlil butun tizim bo'yicha bir marta hisoblanadi va hammaga bir xil berilardi.
- **Tuzatildi:** ruxsati cheklangan odam uchun tahlil o'z xizmatlari doirasida qayta hisoblanadi. Trace boshi, xato tranzaksiyasi va alert sababi ham shunday.

## 16. Sahifa ochilayotganda "0 ta chaqiruv" chiqadi — tuzatildi

*Topildi: 2026-12-25, to'liq tekshiruvda.*

- **Hozir:** Xizmatlar sahifasi yuklanayotganda kartalar 0 va 0% ko'rsatadi.
- **Sabab:** ma'lumot kelmagan holat nol deb o'qilardi.
- **Tuzatildi:** ma'lumot kelguncha "—" turadi.

## 17. Helm bilan birinchi o'rnatish to'xtab qoladi — tuzatildi

*Topildi: 2026-12-25, chart ko'rigida.*

- **Hozir:** `helm install` migratsiya Job'ini kutib, vaqti tugab yiqiladi.
- **Sabab:** Job chart yaratadigan ServiceAccount'ni so'rardi, u esa Job'dan keyin yaratiladi.
- **Tuzatildi:** Job namespace'ning standart hisobi bilan, tokensiz ishlaydi. Chart render qilib tekshirildi, haqiqiy klasterda sinalmagan.
