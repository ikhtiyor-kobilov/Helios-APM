# bugshop-java — javoblar

> Avval o'zingiz HELIOS orqali toping. Bu fayl oxirida ochiladi.

"HELIOS'da" ustuni lab ishga tushgach to'ldiriladi: qaysi sahifa, qanday raqam, necha
daqiqada ko'rindi va HELIOS qayerda adashdi yoki ko'rmadi.

| # | Servis / endpoint | Nosozlik | Kod | Qachon | HELIOS'da |
|---|---|---|---|---|---|
| 1 | storefront, `GET /api/products/{id}` | Heap leak: har ko'rishda 48 KiB `byte[]` statik map'ga yoziladi, hech qachon o'chmaydi. Heap o'sadi, GC vaqti oshadi, oxiri `OutOfMemoryError` va restart | `storefront/.../RecentlyViewed.java:16-19` | ~2–3 soatda OOM | — |
| 2 | storefront, `GET /api/recommendations` | Tashqi `partner` chaqiruvida timeout yo'q; partner 20% holatda 90 s javob bermaydi | `storefront/.../StorefrontApplication.java:27-29` (`partnerClient`), `partner/partner.py:16` | darhol | — |
| 3 | storefront, hamma endpoint | Thread starvation: Tomcat'da 8 ta thread, osilib qolgan partner chaqiruvlari ularni egallaydi, boshqa so'rovlar navbatda kutadi | `storefront/.../application.properties:3` | darhol, to'lqinsimon | — |
| 4 | order-api, `GET /internal/products` | Kesh hech qachon ishlamaydi: kalitda millisekund bor, har so'rov DB'ga boradi va Redis'ga yangi kalit yozadi | `orders/.../CatalogController.java:31` | darhol | — |
| 5 | order-api, `GET /internal/products` | GC bosimi: katalog `String +=` bilan 200 marta qayta quriladi (har so'rovda MB'lab axlat) | `orders/.../CatalogController.java:38` | darhol | — |
| 6 | order-api, `GET /internal/products/{id}` | Mavjud bo'lmagan mahsulot uchun 404 o'rniga 500 (`NoSuchElementException`, `orElseThrow()`); loadgen 41–50 ni ham so'raydi | `orders/.../CatalogController.java:47` | darhol | — |
| 7 | order-api, `GET /internal/orders` | JPA N+1: har buyurtma uchun alohida `order_items` so'rovi va har mahsulot uchun alohida `products` so'rovi (1–10 mijozlarda 60 ta buyurtma) | `orders/.../OrderController.java:62` | darhol | — |
| 8 | order-api, `GET /internal/report` | Sekin SQL: `label LIKE '%gift%'` indekssiz, ~414 ming qatorni to'liq skanerlaydi | `orders/.../OrderController.java:79` | darhol | — |
| 9 | order-api, `POST /internal/checkout` | Lock contention: `static synchronized` metod ichida 350 ms uxlash; checkout'lar bir-birini kutadi, vaqt span'larda ko'rinmaydi (DB emas, kod) | `orders/.../Pricing.java:11,18` | darhol | — |
| 10 | order-api, Hikari pool | Connection leak: `FREE` kupon rad etilganda `Connection` yopilmaydi; pool (10) tugaydi, keyin hamma DB chaqiruvi 3 s kutib `SQLTransientConnectionException` | `orders/.../CouponCheck.java:32` | ~20–30 daqiqa | — |
| 11 | fulfilment, `orders` topic | Zaharli xabar: order-api 1000 dan katta summani `1,234.50` deb yozadi, fulfilment `Double.parseDouble` da yiqiladi; xato ishlovchi cheksiz qayta urinadi, partition to'xtaydi, lag o'sadi, yangi jo'natmalar yo'q | `orders/.../OrderController.java:118`, `fulfilment/.../ShipmentListener.java:30`, `fulfilment/.../FulfilmentApplication.java:19` | birinchi katta buyurtmada | — |
| 12 | order-api v2, `POST /internal/checkout` | Yomon reliz: soliqni 3 ga bo'lish `MathContext`'siz, `ArithmeticException: Non-terminating decimal expansion` — checkout'larning ko'pi 500 | `orders/.../OrderController.java:131` | faqat `RELEASE: v2` | — |
