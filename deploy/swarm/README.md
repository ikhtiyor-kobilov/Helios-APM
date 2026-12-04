# HELIOS — production: GitLab CI/CD → Docker Swarm, faqat VPN

**https://apm.example.com** — gitlab/elastic/registry kabi faqat NetBird VPN
ichida. DNS `192.0.2.1`ga (gateway `br0`) qaraydi, gateway nginx faqat shu
IP'da tinglaydi; internetdan ulanish yo'q.

```
NetBird peer ─► apm.example.com:443  /       ─► gateway nginx   ─► swarm :8081 ─► console ×2 ─► api ×2
                apm.example.com:443  /v1/*   ─►  192.0.2.1      ─► swarm :4318 ─► collector ×1 (HELIOS_DATA_NODE)
                apm.example.com:4317 gRPC    ─►  (203.0.113.50)  ─► swarm :4317 ─┘
                                                     overlay helios-backend ─► clickhouse (HELIOS_DATA_NODE)
                                                                           └─► postgres   (HELIOS_DATA_NODE)
```

| Fayl | Nima |
|---|---|
| `../../.gitlab-ci.yml` | test → deploy:api / deploy:console, rollback, stop (manual, `swarm-deploy` runner; image shu node'da build qilinadi, registry yo'q) |
| `data.yml` | `helios-data` stack: ClickHouse, PostgreSQL (`HELIOS_DATA_NODE` hostname'iga pin) |
| `app.yml` | `helios` stack: collector (1 ta, pin), api (2 ta, start-first, auto-rollback), console (2 ta, nginx; `/api/`ni api'ga proxy qiladi) |
| `agent.yml` | `helios-agent` stack: har node'da bitta otel-agent (host + konteyner metrikalari → `/infrastructure`) |
| `production.env` | prod'dagi sir bo'lmagan farqlar |
| `deploy.sh` | env → network → data stack → `helios migrate` → app stack |
| `../gateway/apm.example.com.conf` | gateway nginx site (192.0.2.1:443 va :4317) |
| `../gateway/gateway-site.sh` | Cloudflare DNS (A → 192.0.2.1, DNS only) + certbot DNS-01 + nginx |

## Bir martalik sozlash

**Node** — label kerak emas: bazalar, collector, api va console
`production.env`dagi `HELIOS_DATA_NODE` hostname'iga pin qilingan. Volume
node'dan node'ga ko'chmaydi, image esa registry yo'qligi sababli faqat build
qilingan node'da (deploy runner'niki) bor — shuning uchun hammasi bitta node'da.
Registry paydo bo'lganda `app.yml`dagi `shortcut:` placement'lari olib
tashlanadi va api/console boshqa node'larga tarqaladi.

RAM: ClickHouse 1.4G limit, Postgres 220M, collector 320M, api 2×192M,
console 2×64M — ~2.4G, ustiga image build. Node 4 GB, swap yo'q: build paytida
xotira tig'iz, shuning uchun deploy'ni yuk kam paytda ishga tushiring.

**GitLab** (`ikhtiyor/HeliosAPM`): CI/CD variables — protected, masked,
environment scope `production`: `CLICKHOUSE_PASSWORD`, `POSTGRES_PASSWORD`,
`HELIOS_BOOTSTRAP_PASSWORD`, `HELIOS_BOOTSTRAP_EMAIL`. Runner: `swarm-deploy`
tegli, Docker socket'li, `HELIOS_DATA_NODE` node'ida — u bo'lmasa deploy
job'lari `pending`da qotib qoladi.
`deploy.sh` dev parollar (`helios_dev`, `helios-change-me`) bilan ishlamaydi.

> Postgres va ClickHouse paroli volume birinchi yaratilganda yoziladi.
> Keyin variable'ni o'zgartirish bazani o'zgartirmaydi — avval `ALTER USER`.

**Gateway** (Cloudflare + sertifikat + nginx; sudo kerak, siz ishga tushirasiz):

```sh
scp -r deploy/gateway ikhtiyor@203.0.113.50:/tmp/helios-gw
ssh -t ikhtiyor@203.0.113.50 sudo bash /tmp/helios-gw/gateway-site.sh
```

Cloudflare yozuvi **DNS only** bo'lishi shart: proxy edge'i `192.0.2.1`ga
yeta olmaydi (522). Sertifikat Let's Encrypt DNS-01 orqali
(`/root/.secrets/cloudflare.ini`), chunki HTTP-01 VPN ichiga kirmaydi.

## Deploy

`main`ga push yoki `v1.2.3` tag → test → manual job'lar:

- **deploy:api** — api image build + trivy, storage, migratsiya, collector + api
  (`deploy.sh`). Console o'z image'ida qoladi; birinchi deploy'da console ham
  build qilinadi.
- **deploy:console** — console image build + trivy, faqat `helios_console`
  (rolling update). Stack avval deploy:api bilan yaratilgan bo'lishi kerak.
- **stop:production** — console, api, collector 0 replica. Bazalar va volume'lar
  qoladi; qayta yoqish — deploy:api (deploy:console 0 replica'ni ko'tarmaydi).

Owner'ni API start'da o'zi yaratadi (`HELIOS_BOOTSTRAP_EMAIL` /
`_PASSWORD`); parol kamida 12 belgi, aks holda api crash-loop qiladi —
`deploy.sh` buni oldindan tekshiradi.

## Agentlar

**Swarm node'larining o'zi** — `agent.yml` (`HELIOS_AGENT_ENABLED=true`,
`production.env`da yoqilgan): deploy'ning 7-qadami har node'ga bitta
`otel-agent`ni global service qilib qo'yadi. U `deploy/agent/otel-agent.yaml`ni
o'qiydi (swarm config, nomida hash), Docker socket va `/`ni **read-only**
mount qiladi, overlay orqali to'g'ridan-to'g'ri `helios_collector:4318`ga
yuboradi — gateway ham, published port ham kerak emas. Konteynerlar
`com.docker.swarm.service.name` bo'yicha nomlanadi (`helios_api.1.xyz` emas).
Root bo'lib ishlaydi: swarm stack'da `group_add` yo'q, socket esa
`root:docker`.

Trading node'ga tegmaslik uchun **birinchi deploy'dan oldin**:

```sh
docker node update --label-add helios.agent=false swarm-3
```

`HELIOS_INGEST_REQUIRE_KEY=true` bo'lsa, `HELIOS_AGENT_API_KEY` CI/CD
variable'i (masked) kerak.

**Boshqa serverlar** (`deploy/agent`) — OTLP ham VPN ichida: yuboradigan
server NetBird peer yoki 192.0.2.0/24 da bo'lishi kerak.

```sh
HELIOS_OTLP_ENDPOINT=https://apm.example.com        # OTLP/HTTP
# gRPC: https://apm.example.com:4317
```

## Parolni o'zgartirish

Postgres parolni faqat volume birinchi yaratilganda o'qiydi (ClickHouse esa har
boot'da env'dan oladi). `POSTGRES_PASSWORD` variable'i o'zgarsa, migrate
`password authentication failed` bilan to'xtaydi. Avval deploy'ni ishga
tushiring (postgres yangi env bilan qayta ko'tariladi), keyin `HELIOS_DATA_NODE` node'ida:

```sh
c=$(docker ps -q --filter label=com.docker.swarm.service.name=helios-data_postgres | head -1)
docker exec "$c" sh -c 'psql -U helios -d helios -c "ALTER USER helios PASSWORD '\''$POSTGRES_PASSWORD'\''"'
```

va deploy'ni qayta ishga tushiring. Qiymat container ichidagi env'dan olinadi,
hech qayerda ko'rinmaydi.

## Konsolning alohida servisga o'tishi (bir martalik)

2026-10-28 dan konsol `helios_console` servisi (o'z image'i:
`helios-console:<sha>`); `:8081` ingress porti `helios_api`dan
unga o'tadi. `docker stack deploy` servislarni nom tartibida yangilaydi, shuning
uchun avval api portni bo'shatadi, keyin console uni oladi. Agar birinchi
deploy `port ... is already in use by service helios_api` bilan to'xtasa,
deploy'ni qayta ishga tushiring — o'sha paytga kelib port bo'sh bo'ladi.
Gateway (`deploy/gateway`) o'zgarmaydi: u avvalgidek `:8081`ga yuboradi.

Bu o'tishdan oldingi image'ga `rollback:production` bilan qaytib bo'lmaydi
(console servisi u paytda bo'lmagan): eski pipeline'ning deploy'ini qayta
ishga tushiring.

## Rollback

**rollback:production** (`docker service rollback` console + api + collector) yoki eski
pipeline'ning deploy'ini qayta ishga tushirish. Schema qaytarilmaydi.

## Backup

`scripts/backup-swarm.sh` — `backup-rotate.sh` (backup → throwaway bazalarga
restore qilib tekshirish → eng yangi 7 tasini saqlash) swarm'da. **`HELIOS_DATA_NODE` node'ida**
(ClickHouse shu yerda; node swarm manager bo'lishi kerak) repo checkout'idan ishlaydi:

```sh
sudo mkdir -p /var/backups/helios && sudo chown "$USER" /var/backups/helios
crontab -e
17 3 * * *  cd /opt/helios && scripts/backup-swarm.sh /var/backups/helios >>/var/log/helios-backup.log 2>&1
```

- Parollar diskka yozilmaydi: skript ularni ishlab turgan servislarning
  spec'idan (`docker service inspect`) oladi — deploy job ularni CI/CD
  variable'laridan qo'ygan.
- `scripts/swarm-compose` backup skriptlari ishlatadigan `docker compose exec`
  / `cp`ni swarm uchun bajaradi: ClickHouse — shu node'dagi task (label
  bo'yicha), PostgreSQL — overlay tarmoqdagi bir martalik `pg_dump`/`psql`
  konteyneri (serverning o'z image'i bilan).
- `data.yml`dagi `clickhouse-backups` volume root'ga tegishli bo'lib
  yaratiladi va ClickHouse unga yoza olmaydi (`Permission denied ….zip.lock`);
  skript har safar `/backups`ni `clickhouse` foydalanuvchisiga beradi.
- Backup shu node diskida qoladi — boshqa joyga (masalan gateway yoki S3)
  nusxa ko'chirish hali sizning tanlovingiz.

## Hali qilinmagan

- ClickHouse shu node diskida (29G, ~10G bo'sh) — TTL'ni kuzating.
