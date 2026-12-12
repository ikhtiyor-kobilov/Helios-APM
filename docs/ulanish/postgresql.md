# PostgreSQL'ning o'zini kuzatish

Ilova span'lari bazani **chaqiruvchi tomondan** ko'rsatadi: qaysi so'rov
yuborildi, qancha kutildi, xato bo'ldimi. HELIOS shu span'lardan har bir SQL'ni
o'z tarixi bilan solishtiradi — sekinlashgan so'rov, N+1, yangi paydo bo'lgan
so'rov incident'ning root cause'iga aynan shu yo'l bilan chiqadi.

Bazaning **o'zi nima qilayotgani** — ulanishlar soni, lock'lar, sequential
scan'lar — span'larda yo'q. Buni OpenTelemetry Collector'ning PostgreSQL
receiver'i o'qiydi va HELIOS'ga OTLP metrikalari sifatida yuboradi. Kod ham,
baza ham o'zgarmaydi.

## 1. Kuzatuvchi foydalanuvchi

```sql
CREATE USER otel WITH PASSWORD '...';
GRANT pg_monitor TO otel;
```

`pg_monitor` statistika view'larini o'qishga yetadi; jadvallarga tegmaydi.

## 2. Collector konfiguratsiyasi

```yaml
receivers:
  postgresql:
    endpoint: orders-db.internal:5432
    username: otel
    password: ${env:POSTGRESQL_PASSWORD}
    databases: [orders]
    collection_interval: 15s
    tls:
      insecure: true        # TLS bo'lsa: ca_file va insecure: false

processors:
  resource:
    attributes:
      - key: service.name
        value: orders-db    # xaritadagi nom bilan BIR XIL bo'lsin
        action: upsert
  batch: {}

exporters:
  otlphttp:
    endpoint: http://<helios-host>:4318

service:
  pipelines:
    metrics:
      receivers: [postgresql]
      processors: [resource, batch]
      exporters: [otlphttp]
```

Image: `otel/opentelemetry-collector-contrib` (receiver faqat contrib'da bor).

## 3. `service.name` nega muhim

HELIOS metrikalarni xaritadagi tugunga **nomi bo'yicha** bog'laydi. Xaritada
baza `peer.service` bo'yicha, u bo'lmasa ilova span'idagi `server.address`
bo'yicha (masalan `shop-db`), u ham bo'lmasa `db.system` bo'yicha
(`postgresql`) nomlanadi. Xaritada qaysi nom chiqqan bo'lsa, metrikalardagi
`service.name` aynan o'sha bo'lsin. Bir xil nom bo'lsa:

- bazaning ulanishlari limitga yetganini (`postgresql.backends` /
  `postgresql.connection.max`) HELIOS **saturation** deb o'qiydi, va u
  root cause reytingida bazaning foydasiga emas, zarariga hisoblanadi;
- metrika explorer'da baza servis sifatida ko'rinadi.

Nom boshqacha bo'lsa, metrikalar alohida "servis" bo'lib qoladi va RCA ularni
bazaga bog'lay olmaydi.


## 4. Wait state'lar va so'rov planlari

Metrikalar bazaning *qanchalik* band ekanini aytadi; **nimaga** band ekanini
receiver'ning ikki hodisasi aytadi (contrib `0.130.0` bilan tekshirilgan):

- `db.server.query_sample` — har `collection_interval`da `pg_stat_activity`
  surati: har bir sessiya, uning holati (`postgresql.state`) va nimani
  kutayotgani (`postgresql.wait_event_type` / `postgresql.wait_event`);
- `db.server.top_query` — `pg_stat_statements`'dagi eng qimmat so'rovlar,
  receiver o'zi olgan `EXPLAIN (FORMAT JSON)` plani bilan
  (`postgresql.query_plan`).

Ikkalasi ham standart holatda **o'chiq** va **log** sifatida keladi:

```yaml
receivers:
  postgresql:
    # ... yuqoridagi sozlamalar ...
    query_sample_collection:
      enabled: true
    top_query_collection:
      enabled: true

service:
  pipelines:
    metrics:
      receivers: [postgresql]
      processors: [resource, batch]
      exporters: [otlphttp]
    logs:                         # hodisalar shu yerdan ketadi
      receivers: [postgresql]
      processors: [resource, batch]
      exporters: [otlphttp]
```

`top_query` uchun bazada `pg_stat_statements` kerak —
`shared_preload_libraries = 'pg_stat_statements'` va **`postgres` bazasida
ham** `CREATE EXTENSION pg_stat_statements;` (receiver uni o'sha yerdan
o'qiydi; bo'lmasa logda `relation "pg_stat_statements" does not exist`).
Plan olish uchun foydalanuvchiga so'rov qilinadigan jadvallarni o'qish huquqi
kerak — aks holda logda `failed to explain statement` chiqadi va so'rov
plansiz ko'rsatiladi. HELIOS logs pillar'i yoqilgan bo'lishi kerak
(`HELIOS_LOGS_ENABLED`).

Console'da **Databases → baza** panelida:

- *What its sessions waited on* — oynadagi **faol** sessiyalar nimani
  kutgani (Lock, IO, LWLock…), ulush bilan. Kutmayotgan faol sessiya — `CPU`.
  Idle (`ClientRead`) sessiyalar va receiver'ning o'z so'rovlari sanalmaydi.
- *Its costliest statements* — jami vaqt bo'yicha, har biri chaqiruvlar
  soni, o'rtacha vaqti, eng ko'p kutgan narsasi va plan daraxti (`Seq Scan`
  ajratib ko'rsatiladi). Bu raqamlar `pg_stat_statements`'ning statistika
  oxirgi reset'dan beri **jami**, oyna uchun emas.

Bu panel bazaning boshqa jamoalar so'rovlarini ham ko'rsatgani uchun,
servislar bo'yicha cheklangan foydalanuvchi uni faqat registry'da o'z
servislari ostiga qo'yilgan baza uchun ko'radi.
