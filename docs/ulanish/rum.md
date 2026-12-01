# Foydalanuvchi tajribasi (RUM / EUM): brauzer va telefon

APM serverda nima bo'lganini ko'rsatadi. RUM esa foydalanuvchi **o'z ekranida**
nimani ko'rganini ko'rsatadi: sahifa necha soniyada ochildi, tugma bosilgandan
keyin qancha kutdi, qaysi skript xatosi chiqdi, telefon ilovasi qayerda yopilib
qoldi. a classic APM buni End User Monitoring (EUM) deb ataydi.

HELIOS'da RUM ikki qismdan iborat:

| Qism | Nima qiladi |
|---|---|
| **RUM ilovasi** (Boshqaruv → RUM ilovalari) | Ilova nomi, platformasi va **ochiq kalit** (`hrum_...`) |
| **Agent** | Brauzerda — HELIOS'ning `helios-rum.js` skripti. Telefonda — standart OpenTelemetry Android yoki Swift SDK |

Ma'lumot collector'ning alohida eshigiga keladi: `/v1/rum/traces` va
`/v1/rum/logs`. Natija console'dagi **Foydalanuvchi tajribasi (EUM)** bo'limida
ko'rinadi.

## Kalit nega ochiq

Brauzer skriptidagi kalitni sahifa kodini ochgan har kim ko'radi. Shuning uchun
RUM kaliti API kaliti emas va maxfiy deb hisoblanmaydi. U faqat quyidagilarga
ruxsat beradi:

- faqat **o'z ilovasining** RUM ma'lumotini yozish: `service.name`ni HELIOS
  ilova nomiga almashtiradi, agent nima yozganidan qat'i nazar;
- faqat ro'yxatdagi **origin'lardan** (masalan `https://shop.example.com`).
  Boshqa saytdagi brauzer `403` oladi;
- ilova bo'yicha soniyasiga **50 ta so'rov** (portlash paytida 500 tagacha).
  Undan ko'pi `429` oladi.

Kalit chiqib ketgan bo'lsa yoki eskirgan bo'lsa, Boshqaruv → RUM ilovalari →
**Yangi kalit** tugmasini bosing. Eski kalit 30 soniya ichida rad etila boshlaydi.

## Brauzer (sayt yoki SPA)

1. Boshqaruv → RUM ilovalari → nom (`shop-web`), platforma **Brauzer**, ruxsat
   etilgan origin'lar (`https://shop.example.com`) → **RUM ilovasini qo'shish**.
2. **Sozlash** tugmasi tayyor tegni ko'rsatadi. Uni har bir sahifaning
   `<head>` qismiga qo'ying:

```html
<script defer src="https://apm.example.com/rum/helios-rum.js"
        data-key="hrum_XXXXXXXXXXXXXXXXXXXXXXXX"
        data-environment="production" data-version="1.4.2"></script>
```

| Atribut | Majburiy | Ma'nosi |
|---|---|---|
| `data-key` | ha | RUM ilovasining ochiq kaliti |
| `data-environment` | yo'q | `deployment.environment.name` |
| `data-version` | yo'q | sayt versiyasi (`service.version`) — deploy'dan keyin solishtirish uchun |
| `data-sample-rate` | yo'q | sessiyalarning qancha qismi yuboriladi, `0..1` (standart `1`) |
| `data-propagate-to` | yo'q | `traceparent` qo'shiladigan boshqa origin'lar, vergul bilan |
| `data-endpoint` | yo'q | collector manzili; standart — skript yuklangan origin |

Skript o'zi ishga tushadi. Qo'lda boshqarish uchun:

```js
HeliosRum.setUser('u-1842')           // enduser.id — faqat siz bergan qiymat
HeliosRum.setAttribute('plan', 'pro')
HeliosRum.addError(err)               // try/catch ichida tutilgan xato
```

### Agent nimani yuboradi

| Ma'lumot | Qanday |
|---|---|
| Sahifa ochilishi | Navigation Timing: DNS, ulanish, TLS, TTFB, DOM, `load` |
| Route almashishi (SPA) | `history.pushState`/`popstate`: yangi "ko'rinish" |
| Core Web Vitals | Google'ning `web-vitals` kutubxonasi: LCP, INP, CLS, FCP, TTFB va ularning bahosi |
| JS xatolari | `error`, `unhandledrejection`: tur, xabar, stack, `fayl:qator` |
| fetch va XHR | client span: metod, URL (query'siz), status, davomiyligi |
| Sessiya | 30 daqiqa harakatsizlik yoki 4 soat — yangi sessiya |

**Backend bilan bog'lanish.** Sahifaning o'z origin'iga ketadigan har bir
`fetch`/XHR'ga agent `traceparent` sarlavhasini qo'shadi. Natijada server span'i
brauzer span'ining bolasi bo'ladi va trace tugma bosilgan joydan boshlab
ma'lumotlar bazasigacha bitta bo'lib ko'rinadi. Boshqa origin'dagi API uchun uni
`data-propagate-to`ga yozing va o'sha API CORS'da `traceparent` sarlavhasiga
ruxsat berishi kerak (`Access-Control-Allow-Headers: traceparent`). Aks holda
brauzer so'rovni to'xtatadi. Agent aynan shu sababli boshqa origin'ga sarlavhani
o'zicha qo'shmaydi.

Server sahifani o'zi chizsa, `<meta name="traceparent" content="00-...-...-01">`
tegi sahifa ochilishini o'sha server so'rovining trace'iga ulaydi.

**Maxfiylik.** URL'ning query va fragment qismi brauzerdan chiqmaydi. Telefon
SDK'si yoki boshqa yuboruvchi ularni yuborsa ham, Helios saqlashdan oldin har
bir URL'dan (xato matni, stack, span nomi va atributlari ichidagilardan ham)
query, fragment va `login:parol@` qismini olib tashlaydi. Yo'ldagi
raqam, UUID va uzun hex identifikatorlar `{id}` bilan almashtiriladi
(`/orders/1842` → `/orders/{id}`). Foydalanuvchining IP manzili saqlanmaydi.
`enduser.id` faqat `setUser` bilan berilganda yoziladi.

### Ochiq sayt uchun ochiq manzil

`apm.example.com` faqat VPN ichida ochiladi. Internetdagi tashrif buyuruvchining
brauzeri `/rum/helios-rum.js` va `/v1/rum/` manzillariga yeta olmaydi. Ochiq sayt
uchun bu ikki yo'lni ochiq manzilga chiqarish kerak:
`deploy/gateway/rum-public.conf.example` faylida tayyor nginx bloki bor (faqat shu
ikki yo'l, qolgan HELIOS yopiq qoladi). Keyin tegdagi `src`ni o'sha manzilga
almashtiring.

## Telefon (Android, iOS)

HELIOS'ning alohida mobil SDK'si yo'q: OpenTelemetry'ning standart SDK'lari
ishlatiladi —
[opentelemetry-android](https://github.com/open-telemetry/opentelemetry-android)
va [opentelemetry-swift](https://github.com/open-telemetry/opentelemetry-swift).
RUM ilovasini platformasi **Android** yoki **iOS** qilib yarating. Keyin SDK'ning
OTLP exporter'ini shunday sozlang:

| Sozlama | Qiymat |
|---|---|
| traces endpoint | `https://apm.example.com/v1/rum/traces` |
| logs endpoint | `https://apm.example.com/v1/rum/logs` |
| protokol | `http/protobuf` (JSON ham bo'ladi) |
| sarlavha | `X-Helios-Rum-Key: hrum_...` |
| resource | `service.version=<ilova versiyasi>`, `deployment.environment.name=production` |

HELIOS SDK'lar yuboradigan standart hodisalarni taniydi:

| SDK yuboradi | Console'da |
|---|---|
| `app.crash` (Android), `device.crash` (Swift) | Yopilib qolishlar: tur, xabar, stack, ekran |
| `device.anr` | Qotib qolish (ANR) |
| `AppStart` / `app.start` span'lari, `start.type` / `app.start.type` | Ishga tushish: cold / warm / hot, p50 va p90 |
| `Resumed` span'lari va `app.screen.name` | Ekranlar |
| HTTP client span'lari | Tarmoq so'rovlari va ular boshlagan server trace'lari |
| `session.id`, `session.start`, `session.end` | Sessiyalar |
| `app.jank`, `network.change` | Saqlanadi, sessiya ichida ko'rinadi |

Ilovaning oddiy log qatorlari (`event.name`siz) odatdagi Logs bo'limiga tushadi.

## Console

**Foydalanuvchi tajribasi (EUM)** bo'limida:

- **Ro'yxat**: har bir ilova — sessiyalar, ochilishlar, xatolar, xatoli
  sessiyalar ulushi, LCP/INP/CLS p75 (Google chegaralari bo'yicha rangda),
  muvaffaqiyatsiz so'rovlar.
- **Ilova (brauzer)**: Umumiy (har bir vital'ning p75 qiymati va o'lchovlarning
  yaxshi / yaxshilash kerak / yomon taqsimoti), Sahifalar, Skript xatolari,
  So'rovlar, Sessiyalar, Brauzerlar va qurilmalar.
- **Ilova (telefon)**: Umumiy (yopilib qolmagan sessiyalar ulushi), Yopilib va
  qotib qolishlar, Ekranlar, Ishga tushish, Tarmoq so'rovlari, Sessiyalar,
  Qurilmalar.

Har bir xato ochilganda avval **brauzer yoki telefon yozgan xabar** ko'rsatiladi,
keyin stack, qaysi sahifa, brauzer va versiyada chiqqani hamda oxirgi holatlar.
Har bir holatda sessiya va trace havolasi bor. Sessiya ochilganda undagi barcha
hodisa va so'rovlar vaqt tartibida ko'rinadi.

## Konsolning o'zini kuzatish

RUM ilovasini yaratayotganda **Shu konsolni u bilan kuzatish** belgisini qo'ying.
HELIOS console'ining o'zi shu ilovaga RUM yuboradi: qaysi sahifa sekin ochilyapti,
qaysi xato chiqyapti. Bir vaqtning o'zida faqat bitta ilova bunday bo'lishi
mumkin.

## Tekshirish

```bash
# Kalit to'g'riligi: 200 va {} — yaxshi; 401 — kalit noto'g'ri; 403 — origin yoki ilova o'chiq
curl -s -o /dev/null -w '%{http_code}\n' -X POST \
  'https://apm.example.com/v1/rum/logs?key=hrum_XXXXXXXXXXXXXXXXXXXXXXXX' \
  -H 'Content-Type: text/plain' --data '{}'

# Skript yetib kelyaptimi
curl -sI https://apm.example.com/rum/helios-rum.js | head -5
```

Brauzerda: DevTools → Network → `v1/rum` filtri. Sahifa yopilganda oxirgi
paket `sendBeacon` bilan ketadi (Type: `ping`).
