# HELIOS konsoli: oʻzbekcha tarjima standarti

Bu hujjat `web/console/src/i18n/locales/uz.ts` (va undan yasaladigan
`internal/i18n/catalog/uz.json`) uchun yagona qoidalar manbai. Yangi matn
qoʻshganda yoki tahrirlaganda shu hujjatga qarang. Qoidalarning bir qismini
`web/console/src/i18n/uzStyle.test.ts` avtomatik tekshiradi.

Maqsad: operator matnni birinchi oʻqishda tushunsin, bir tushuncha hamma
sahifada bir xil atalsin, loglar, kod va xalqaro hujjatlarda uchraydigan
atamalarni esa taniy olsin.

## 1. Imlo

| Qoida | Toʻgʻri | Notoʻgʻri |
|---|---|---|
| oʻ, gʻ — U+02BB `ʻ` | `koʻrish`, `bogʻliq` | `ko‘rish`, `ko'rish`, `ko`rish` |
| Tutuq belgisi — U+02BC `ʼ` | `maʼlumot`, `taʼsir` | `ma’lumot`, `ma'lumot` |
| Lotin yozuvidagi chet soʻzga qoʻshimcha — `ʼ` bilan | `traceʼlar`, `SDKʼda`, `p99ʼidan` | `trace’lar`, `trace-lar`, `tracelar` |
| Qoʻshtirnoq | `“kim”` | `"kim"` (matn ichida) |
| Oʻnlik kasr — vergul | `4,2 σ` | `4.2 σ` |
| Son va hisob soʻzi | `{count} ta span` | `{count} spanlar` |
| Placeholder qoʻshimchasi — qoʻshib yoziladi: qiymatdan keyin toʻgʻridan-toʻgʻri, nomdan keyin `ʼ` bilan | `{duration}dan beri`, `{service}ʼning egasi` | `{duration} dan`, `{service} ning` |
| Foizga qoʻshimcha — soʻz bilan; kod va nomga — `ʼ` bilan | `80 foizdan`, `APIʼga`, `service.namespaceʼni` | `80% dan`, `API ga` |
| Koʻpaytuvchi — `baravar` | `uch baravar sekin` | `barobar` |
| Placeholderʼga oʻzbekcha soʻz tushsa (`bu sahifa`), qoʻshimcha qiymatning oʻziga yoziladi | `Bu sahifada` + `{what} nimadir…` | `{what}ʼdagi` |

`ʻ` va `ʼ` — harf belgilari (Unicode “modifier letter”), tinish belgisi
emas: soʻz qidiruvda, ikki marta bosib belgilashda va satr koʻchishida butun
qoladi. Konsol shrifti (Golos Text) ularni oʻz ichiga oladi.

## 2. Qaysi atama tarjima qilinadi, qaysi biri yoʻq

**Saqlanadi** — sohada xalqaro qabul qilingan, operator log, kod, CLI va
hujjatlarda aynan shu shaklda koʻradigan atamalar. Gap ichida kichik harf
bilan, qoʻshimcha `ʼ` orqali: `traceʼlar`, `deployʼdan keyin`.

**Tarjima qilinadi** — umumiy tushunchalar, oʻzbekchada aniq va keng
ishlatiladigan muqobili borlari.

**Ikkalasi** — oʻzbekcha atama yangi boʻlsa, maʼlumotnoma va izohlarda
birinchi marta asl atama qavs ichida beriladi: `kritik yoʻl (critical path)`.
Tugma va ustun nomlarida qavs ishlatilmaydi.

## 3. Lugʻat

### Saqlanadigan atamalar

| Atama | Izoh |
|---|---|
| trace, span, endpoint | Tracing asoslari. `traceʼlar`, `span`ning ota spanʼi |
| deploy, commit, build, release | CI/CD. `deployʼlar`, `deployʼdan keyin` |
| heap, runtime, pool, event loop | Runtime atamalari |
| host, node, tier | Infratuzilma; tier — APM maʼnosida xizmat nusxalari guruhi |
| timeout, retry, backoff, jitter, circuit breaker, idempotent | Barqarorlik naqshlari; izohda birinchi marta oʻzbekcha tushuntiriladi |
| sampling, exporter, receiver, collector, pipeline, SDK, OTLP | OpenTelemetry atamalari |
| p50, p95, p99, CPU, API, HTTP, SQL, URL, ID | Qisqartmalar oʻzgarmaydi |
| stack trace, exception | Xato hisobotlari |
| consumer, producer, topic, partition, lag | Navbatlar (Kafka) |
| client (span turi, kod klienti) | `client spanʼlari`, `4xx client xatolari`; xaridor yoki tenant — `mijoz` |
| postmortem, runbook, playbook | Insident jarayoni; matnda `postmortem (insidentdan keyingi tahlil)` |
| Mahsulot va brend nomlari | HELIOS, PostgreSQL, ClickHouse, Redis, Telegram, Slack, OpenTelemetry |

### Tarjima qilinadigan atamalar

| English | Oʻzbekcha | Eslatma |
|---|---|---|
| service | xizmat | `servis` emas |
| application | ilova | |
| request | soʻrov | |
| response | javob | |
| error | xato | `xatolik` — natija emas, holat haqida gapirilganda |
| latency | javob vaqti | `kechikish` emas: “nimadir kech qoldi” deb oʻqiladi; queue lag — `navbat kechikishi` |
| throughput | soʻrovlar oqimi | vaqt birligidagi soʻrovlar soni; `oʻtkazuvchanlik` (quvur sigʻimi) va `yuklama` (CPU) emas |
| alert | ogohlantirish | |
| firing (alert) | faol | `ishlamoqda` emas: “hech narsa ishlamayapti” buzilish deb oʻqiladi |
| incident | insident | |
| dashboard | boshqaruv paneli | |
| health | holat | `Health qoidasi` → `Holat qoidasi` |
| status | holat | HTTP status kodi: `status kodi` |
| policy | siyosat | `Policyʼlar` → `Siyosatlar` |
| rule | qoida | |
| threshold | chegara | |
| limit | chegara | resurs chegarasi: `xotira chegarasi`, `CPU chegarasi`, `ulanishlar chegarasi` |
| baseline | odatdagi qiymat | |
| normal (holat) | meʼyorda | |
| minimum / maximum | minimum / maksimum | oʻzbek adabiy soʻzlari; gapda `eng kichik / eng katta` ham boʻladi |
| average / mean | oʻrtacha | |
| synthetic check | sintetik tekshiruv | |
| sampling | namuna olish | `tail sampling` kabi turi nomi saqlanadi |
| critical path | kritik yoʻl | |
| root (span) | ildiz | `Root’dan` → `Ildizdan` |
| root cause | ildiz sabab | `asosiy sabab` emas: asosiy — eng katta, ildiz — eng birinchi |
| median | mediana | `oʻrtacha` — faqat average uchun |
| parent / child span | ota / bola span | |
| garbage collection (GC) | xotira tozalash (GC) | |
| leak | sizish | `xotira sizishi`, `ulanish sizishi`; `leak` soʻzi matnda qolmaydi |
| connection pool | ulanishlar poolʼi | |
| database | maʼlumotlar bazasi, qisqa: baza | |
| query | soʻrov | DB: `SQL soʻrovi` |
| query plan | soʻrov rejasi | |
| route | marshrut | HTTP route |
| backend (tashqi bogʻliqlik) | tashqi xizmat | |
| bucket (vaqt) | vaqt oraligʻi | |
| email | elektron pochta, qisqa: e-pochta | |
| audit log | audit jurnali | |
| login | kirish | parol yoki kalit maʼnosida (credential): `kirish maʼlumoti` |
| key (Redis, lugʻat) | kalit | `kesh kaliti`; API key ham `kalit` |
| restart | qayta ishga tushirish | |
| scale | masshtablash | |
| capacity | sigʻim | `quvvat` emas |
| healthy (davr) | meʼyorda | `sogʻlom davr` emas; holat qiymati `Sogʻlom` qoladi |
| account | akkaunt | `hisob` emas: u hisobot va hisoblash maʼnosida band |
| session (kirish) | sessiya | `seans` emas |
| disable / enable (akkaunt) | faolsizlantirish / yoqish | `oʻchirish` — delete uchun band |
| settings | sozlamalar | |
| user | foydalanuvchi | |
| team | jamoa | |
| owner | egasi | |
| environment | muhit | |
| instance | nusxa | |
| profiler | profayler | |
| interval | oraliq | |
| timeout (maydon nomi) | kutish muddati | atama sifatida `timeout` qoladi |
| incident | insident | `hodisa` — Hodisalar (events) sahifasi uchun band |
| event | hodisa | |
| retire (xizmat) | arxivlash | `nafaqaga chiqarish` emas; restore — `arxivdan qaytarish` |
| purge | butunlay tozalash | |
| dependency | chaqirilgan xizmat; roʻyxat nomi: `Chaqiradigan xizmatlari` | `bogʻliqlik` emas: foydalanuvchi tushunmadi (2026-12-01) |
| process (OS) | dastur; xizmatning bittasi: nusxa | `jarayon` emas; `sozlash jarayoni` kabi umumiy maʼnoda qoladi |
| refused (connection) | qabul qilmadi | `rad etdi` emas |
| the other side | chaqirilgan xizmat | `narigi tomon` emas |
| symptom | koʻrinib turgan muammo, natija | `alomat` emas |
| the count stops rising | xatolar soni boshqa koʻpaymaydi | `son oʻsishdan toʻxtaydi` emas |

## 4. Uslub

- Tugma va menyu bandi — harakat nomi: `Saqlash`, `Oʻchirish`,
  `Qayta urinish`. Buyruq mayli emas (`Saqlang` emas).
- Izoh, maslahat va tavsiya — siz-shakli, buyruq mayli: `Kalitni yangilang`.
- Sarlavha — qisqa ot birikmasi, oxirida nuqta yoʻq.
- Bitta gap — bitta fikr. Inglizcha gap tuzilishini koʻchirmang: avval
  nima boʻlganini, keyin nima qilishni ayting.
- Hamkasbingizga ogʻzaki qanday aytsangiz, shunday yozing. Inglizcha soʻzni
  soʻzma-soʻz tarjima qilmang: `nothing was accepting connections on that
  port` → `bu portda hech qanday dastur ishlamayotgan edi`, `ulanish qabul
  qiladigan jarayon yoʻq edi` emas. Kerak boʻlsa, “Yaʼni …” bilan oddiy
  maʼnosini qoʻshing. Yangi matnni qoʻshishdan oldin uni ovoz chiqarib oʻqing.
- Kod, buyruq, atribut nomi va konfiguratsiya kaliti oʻzgarmaydi va
  tarjima qilinmaydi: `service.instance.id`, `HELIOS_SELF_METRICS_ENABLED=true`.
- `{placeholder}`lar oʻzgarmaydi; soʻz tartibi oʻzbekchaga mos joylashtiriladi.
