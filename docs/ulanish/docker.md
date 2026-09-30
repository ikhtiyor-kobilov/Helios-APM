# Docker konteynerlari va host metrikalari

Span'lar so'rov **qancha kutganini** ko'rsatadi, lekin **nima uchun**
kutganini emas. Konteyner o'z CPU limitiga urilgan bo'lsa, xotirasi tugagan
bo'lsa yoki host'ning o'zi band bo'lsa, span'da buning izi yo'q — faqat
latency oshadi. Bu qo'llanma o'sha qismni OpenTelemetry Collector'ning ikkita
receiver'i bilan to'ldiradi:

- `docker_stats` — har bir konteynerning CPU'si (limitiga nisbatan), CPU
  throttling, xotirasi;
- `hostmetrics` — host'ning CPU, xotira va disk bandligi.

Ilova kodi ham, Dockerfile ham o'zgarmaydi.

## 1. HELIOS nimani o'qiydi

| Metrika | RCA'da nima bo'ladi |
|---|---|
| `container.cpu.utilization` ÷ `container.cpu.limit` (limit bo'lmasa `container.cpu.logical.count`) | konteyner CPU'si 85% dan oshsa — **saturation** |
| `container.cpu.throttling_data.throttled_periods` ÷ `…periods` | davrlarning 25% i throttle bo'lsa — **saturation** va `CPU_THROTTLING` playbook |
| `container.memory.percent` | 85% dan oshsa — **saturation**, `MEMORY_PRESSURE` |
| `container.memory.fails` oynada o'ssa | xotira limitiga urilgan — **saturation** (faqat cgroup v1) |
| `system.cpu.utilization` (`idle` dan tashqari hammasi) | host CPU'si |
| `system.memory.utilization` (`state=used`) | host xotirasi |
| `system.filesystem.utilization` (read-only mount'lardan tashqari) | disk to'lishi |

Ikki narsa ataylab **o'qilmaydi**:

- `container.cpu.utilization` yolg'iz kelsa. Bu bitta yadroga nisbatan foiz
  (250 = ikki yarim yadro): yadrolar soni yonida bo'lmasa, 90 ning yaxshi yoki
  yomonligini aytib bo'lmaydi.
- `container.cpu.shares` — bu sozlama (1024), o'lchov emas.

**Throttling nega alohida.** `--cpus 2` bilan ishlayotgan konteyner 16
yadroli host'da atigi 12% band ko'rinadi, lekin har 100ms davrning boshida
kvotasini tugatib, qolgan vaqt kutib turadi. Ko'pincha sababi — runtime
host'ning 16 yadrosini ko'rib, 16 ta thread ochgani (`GOMAXPROCS`, JVM'ning
`ActiveProcessorCount`, worker soni). Yechim CPU saturation'nikidan boshqa,
shuning uchun playbook ham boshqa.

## 2. Konteyner metrikalarini servisga bog'lash

HELIOS metrikani servisga `service.name` resource atributi orqali bog'laydi.
`docker_stats` bu atributni o'zi qo'ymaydi, lekin konteynerning environment
o'zgaruvchisidan olib qo'ya oladi. OpenTelemetry bilan instrument qilingan
konteynerda `OTEL_SERVICE_NAME` allaqachon bor — span'lardagi nom ham shu:

```yaml
docker_stats:
  env_vars_to_metric_labels:
    OTEL_SERVICE_NAME: service.name
```

Shunda konteynerning CPU'si aynan o'sha servisning span'lari bilan bir joyga
tushadi. `OTEL_SERVICE_NAME` qo'yilmagan konteynerlar (baza, Redis, nginx)
nomsiz qoladi — ular uchun Compose label'idan foydalaning:

```yaml
docker_stats:
  container_labels_to_metric_labels:
    com.docker.compose.service: service.name
```

Ikkalasini birga yozsangiz, **label yutadi** (receiver avval env'ni, keyin
label'ni yozadi). Shuning uchun faqat Compose servis nomi span'lardagi nom
bilan bir xil bo'lganda ikkalasini birga ishlating.

## 3. Collector konfiguratsiyasi

```yaml
receivers:
  docker_stats:
    endpoint: unix:///var/run/docker.sock
    # Receiver standart holatda API 1.25 bilan so'raydi; yangi Docker (bu
    # host'da 29.8.1) undan pastini rad etadi: "client version 1.25 is too
    # old. Minimum supported API version is 1.40". Qiymat `docker version`
    # dagi API'dan katta bo'lmasin.
    api_version: "1.44"
    collection_interval: 15s
    env_vars_to_metric_labels:
      OTEL_SERVICE_NAME: service.name
    metrics:
      # Ular standart holatda o'chiq, lekin HELIOS'ga aynan shular kerak.
      container.cpu.limit: { enabled: true }
      container.cpu.logical.count: { enabled: true }
      container.cpu.throttling_data.periods: { enabled: true }
      container.cpu.throttling_data.throttled_periods: { enabled: true }
      container.memory.fails: { enabled: true }

  hostmetrics:
    root_path: /hostfs
    collection_interval: 30s
    scrapers:
      cpu:
        metrics:
          system.cpu.utilization: { enabled: true }
      memory:
        metrics:
          system.memory.utilization: { enabled: true }
      filesystem:
        metrics:
          system.filesystem.utilization: { enabled: true }
        exclude_fs_types:
          fs_types: [squashfs, overlay, tmpfs, devtmpfs, nsfs, proc, sysfs]
          match_type: strict

processors:
  resourcedetection:
    detectors: [system]
  # Host metrikalari hech qaysi servisga tegishli emas. Nom qo'yilmasa ular
  # "unknown_service" bo'lib keladi va ko'rish huquqi (scope) ularni
  # hech kimga ko'rsatmaydi.
  resource/host:
    attributes:
      - { key: service.name, value: infra, action: insert }
  batch: {}

exporters:
  otlphttp:
    endpoint: http://<helios-host>:4318
    # headers: { Authorization: "Bearer <kalit>" }   # kalit majburiy bo'lsa

service:
  pipelines:
    metrics/containers:
      receivers: [docker_stats]
      processors: [batch]
      exporters: [otlphttp]
    metrics/host:
      receivers: [hostmetrics]
      processors: [resourcedetection, resource/host, batch]
      exporters: [otlphttp]
```

`resource/host` da `action: insert` — faqat nom yo'q bo'lsa qo'yadi.
Konteyner pipeline'iga bu processor **qo'shilmaydi**: aks holda
`OTEL_SERVICE_NAME` topilmagan konteynerlar ham `infra` bo'lib qoladi va
host'ning bir qismidek o'qiladi.

## 4. Compose servisi

```yaml
services:
  otel-agent:
    image: otel/opentelemetry-collector-contrib:0.120.0
    command: ["--config=/etc/otel/config.yaml"]
    # Docker socket root:docker egaligida; image esa 10001 foydalanuvchi
    # bilan ishlaydi. Guruh ID'si host'da: getent group docker
    group_add: ["${DOCKER_GID:-999}"]
    # Host'ning hostname'i. Busiz resourcedetection konteynerning ID'sini
    # (masalan e0df6199562a) host.name deb yozadi va RCA eslatmasi host'ni
    # shu nom bilan ataydi.
    uts: host
    volumes:
      - ./otel-agent.yaml:/etc/otel/config.yaml:ro
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /:/hostfs:ro
    restart: unless-stopped
```

`/:/hostfs:ro` — `hostmetrics` host'ning `/proc` va disklarini konteyner
ichidan emas, host'nikidan o'qishi uchun. Busiz u konteynerning o'zini
o'lchaydi.

## 5. Tekshirish

Bir-ikki daqiqadan keyin metrika explorer'da `container.cpu.utilization`
servis nomlari bilan ko'rinishi kerak. Nomsiz (`unknown_service`) bo'lib
kelsa, 2-bo'limga qayting: konteynerda `OTEL_SERVICE_NAME` yo'q.

Konteyner va host nomlari servislar ro'yxatida ham paydo bo'ladi (`postgres`,
`redis`, `infra`...), lekin ularga **avtomatik SLO va qoidalar yozilmaydi**:
bu himoya faqat span yuborgan servisga beriladi. Metrika yoki log'ning
o'zi so'rov emas, va DB konteynerining "availability"si hech qachon ma'lumot
ko'rmaydi. `unknown_service` ga ham yozilmaydi — unga nomsiz agentlarning
hammasi tushadi.

Throttling'ni qo'lda ko'rish:

```sh
docker compose exec <servis> cat /sys/fs/cgroup/cpu.stat
```

`nr_throttled` / `nr_periods` — HELIOS hisoblaydigan ulushning o'zi.
HELIOS uni oynada kamida 300 ta davr (100ms'lik davrda 30 soniya ishlash)
bo'lgandagina baholaydi: bo'sh turgan konteyner bir necha o'nta davr ishlaydi,
va 22 tadan 4 tasi throttle bo'lgani hech narsa demaydi.

## 6. RCA'da host

Incident'da **hamma yo'l birdek sekinlashsa** va xato ham, to'lgan servis
ham bo'lmasa, HELIOS hech bir servisni root cause deb ko'rsatmaydi va buni
eslatmada aytadi. Host metrikalari kelayotgan bo'lsa, eslatma aniqroq bo'ladi:

- host limitga yetgan bo'lsa — uni nomi va resursi bilan ataydi
  (`master (CPU at 97%)`): bitta Docker host'dagi hamma konteyner bir CPU'ni
  bo'lishadi, va umumiy sabab eng ehtimoli shu;
- host'lar o'lchangan-u, hech biri limitda bo'lmasa — noma'lum qolgani faqat
  tarmoq va DNS ekanini aytadi.

Host'lar incident servislari bilan cheklanmay o'qiladi (host hammasini
ko'taradi), lekin ko'rish huquqi bilan cheklanadi: `infra` ni ko'ra olmaydigan
foydalanuvchi eslatmada host'ni ko'rmaydi.

## 7. Bu host'da sinalgan

2026-09-30 da shu konfiguratsiya `otel/opentelemetry-collector-contrib:0.120.0`
bilan Docker 29.8.1 ustida ishga tushirildi va chiqishi HELIOS'ning saturation
hisobidan o'tkazildi. Eski hisob host'ni "CPU 99%" (`idle` qatori) va
`helios-api` ni "CPU 49%" (bir yadroning 0.49 foizi) deb o'qigan bo'lardi;
yangisi — 12.7% va 0.7% (0.75 yadro limitiga nisbatan). Ikkala so'rov
(servis resurslari va host'lar) shu nuqtalar ustida ClickHouse 24.8'da
ishlatildi; 100% ga to'la read-only squashfs qatori natijaga kirmadi.

Shu kuni keyinroq konfiguratsiya **deploy qilingan stack** (`22ce7cb`) ga
ulandi: `docker_stats` va `hostmetrics` `:4318` orqali keldi, nomlar kutilgandek
tushdi (`helios-api` → `helios`, host → `infra`, DB'lar Compose nomi bilan), va
servis resurslari hamda host so'rovi jonli ClickHouse'da ishladi — host
`master`, `helios-api` ning throttling ulushi oynada 16%. Ikki narsa ochildi:
metrika yuborgan har bir nomga avtomatik SLO yozilayotgan edi (tuzatildi, 5-bo'lim),
va konteyner CPU'si bitta 15 soniyalik namunaning peak'idan baholanadi —
TODO.md → RCA.
