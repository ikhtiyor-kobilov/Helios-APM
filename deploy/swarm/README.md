# HELIOS — production: GitLab CI/CD → Docker Swarm, faqat VPN

**https://apm.example.com** — gitlab/elastic/registry kabi faqat NetBird VPN
ichida. DNS `192.0.2.1`ga (gateway `br0`) qaraydi, gateway nginx faqat shu
IP'da tinglaydi; internetdan ulanish yo'q.

```
NetBird peer ─► apm.example.com:443  /       ─► gateway nginx   ─► swarm :8081 ─► console ×2 ─► api ×2
                apm.example.com:443  /v1/*   ─►  192.0.2.1      ─► swarm :4318 ─► collector ×1 (swarm-2)
                apm.example.com:4317 gRPC    ─►  (203.0.113.50)  ─► swarm :4317 ─┘
                                                     overlay helios-backend ─► clickhouse (swarm-1)
                                                                           └─► postgres   (swarm-2)
```

| Fayl | Nima |
|---|---|
| `../../.gitlab-ci.yml` | test → docker-image → trivy → deploy (manual, `swarm-deploy` runner) |
| `data.yml` | `helios-data` stack: ClickHouse, PostgreSQL (node label'ga pin) |
| `app.yml` | `helios` stack: collector (1 ta, pin), api (2 ta, start-first, auto-rollback), console (2 ta, nginx; `/api/`ni api'ga proxy qiladi) |
| `agent.yml` | `helios-agent` stack: har node'da bitta otel-agent (host + konteyner metrikalari → `/infrastructure`) |
| `production.env` | prod'dagi sir bo'lmagan farqlar |
| `deploy.sh` | env → network → data stack → `helios migrate` → app stack |
| `../gateway/apm.example.com.conf` | gateway nginx site (192.0.2.1:443 va :4317) |
| `../gateway/gateway-site.sh` | Cloudflare DNS (A → 192.0.2.1, DNS only) + certbot DNS-01 + nginx |

## Bir martalik sozlash

**Node label'lar** (swarm-1'da):

```sh
docker node update --label-add helios.clickhouse=true swarm-1
docker node update --label-add helios.postgres=true   swarm-2
docker node update --label-add helios.collector=true  swarm-2
```

swarm-3'ga ma'lumot qo'yilmaydi — u yerda trading robot. RAM: ClickHouse
1.4G limit, Postgres 220M, collector 320M, api 2×192M; har node 4 GB, swap yo'q.

**GitLab** (`ikhtiyor/HeliosAPM`): CI/CD variables — protected, masked,
environment scope `production`: `CLICKHOUSE_PASSWORD`, `POSTGRES_PASSWORD`,
`HELIOS_BOOTSTRAP_PASSWORD`, `HELIOS_BOOTSTRAP_EMAIL`, va `read_registry`
deploy token: `DEPLOY_REGISTRY_USER` / `DEPLOY_REGISTRY_PASSWORD`.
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

`main`ga push yoki `v1.2.3` tag → test, build, trivy → **deploy:production**
(manual). Owner'ni API start'da o'zi yaratadi (`HELIOS_BOOTSTRAP_EMAIL` /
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
tushiring (postgres yangi env bilan qayta ko'tariladi), keyin swarm-2'da:

```sh
c=$(docker ps -q --filter label=com.docker.swarm.service.name=helios-data_postgres | head -1)
docker exec "$c" sh -c 'psql -U helios -d helios -c "ALTER USER helios PASSWORD '\''$POSTGRES_PASSWORD'\''"'
```

va deploy'ni qayta ishga tushiring. Qiymat container ichidagi env'dan olinadi,
hech qayerda ko'rinmaydi.

## Konsolning alohida servisga o'tishi (bir martalik)

2026-10-28 dan konsol `helios_console` servisi (o'z image'i:
`$CI_REGISTRY_IMAGE/console:<sha>`); `:8081` ingress porti `helios_api`dan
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
restore qilib tekshirish → eng yangi 7 tasini saqlash) swarm'da. **swarm-1'da**
(ClickHouse shu yerda, manager ham shu) repo checkout'idan ishlaydi:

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
- Backup swarm-1 diskida qoladi — boshqa joyga (masalan gateway yoki S3)
  nusxa ko'chirish hali sizning tanlovingiz.

## Hali qilinmagan

- ClickHouse swarm-1 diskida (29G, ~10G bo'sh) — TTL'ni kuzating.
