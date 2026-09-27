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
baza `peer.service` bo'yicha, u bo'lmasa `db.system` bo'yicha nomlanadi
(`postgresql`). Metrikalardagi `service.name` o'sha nom bilan bir xil bo'lsa:

- bazaning ulanishlari limitga yetganini (`postgresql.backends` /
  `postgresql.connection.max`) HELIOS **saturation** deb o'qiydi, va u
  root cause reytingida bazaning foydasiga emas, zarariga hisoblanadi;
- metrika explorer'da baza servis sifatida ko'rinadi.

Nom boshqacha bo'lsa, metrikalar alohida "servis" bo'lib qoladi va RCA ularni
bazaga bog'lay olmaydi.

