#!/usr/bin/env bash
# The ingest soak: a throwaway ClickHouse, PostgreSQL and collector taking
# steady traffic for hours, sampled every minute, with an exact count of what
# was stored at the end. Nothing here touches the stack in docker-compose.yml:
# every container and volume is named soak-* and removed at the end.
#
#   make soak                          (2 hours, 50 traces/s = 350 spans/s + 150 logs/s)
#   SOAK_SECONDS=86400 SOAK_RATE=100 make soak
#
# Needs docker, python3, curl and the image `make image` builds
# (HELIOS_IMAGE, default helios:local). The samples are written to
# $SOAK_OUT/samples.csv; the summary is printed and written beside them.
#
# What fails the soak, because each is a fact and not a judgement:
#   - a span or log line the loader was told was accepted is not stored, or is stored twice
#   - the collector reports lost, dropped or corrupt records, or restarts
# What it reports for a person to judge: the growth of the collector's heap,
# goroutines and resident memory and of ClickHouse's active parts, first
# quarter of the run against the last.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SECONDS_TOTAL=${SOAK_SECONDS:-7200}
RATE=${SOAK_RATE:-50}
INTERVAL=${SOAK_INTERVAL:-60}
OUT=${SOAK_OUT:-$ROOT/data/soak/$(date -u +%Y%m%dT%H%M%SZ)}
IMAGE=${HELIOS_IMAGE:-helios:local}
CH_IMAGE=${CH_IMAGE:-clickhouse/clickhouse-server:24.8-alpine}
PG_IMAGE=${PG_IMAGE:-postgres:16-alpine}
PORT=${SOAK_PORT:-24318}
PPROF_PORT=${SOAK_PPROF_PORT:-26060}
NET=soak-net
URL=http://127.0.0.1:$PORT
PREFIX=$((RANDOM % 200 + 20))

cleanup() {
  [ -n "${LOADER:-}" ] && kill "$LOADER" 2>/dev/null || true
  if [ -z "${SOAK_KEEP:-}" ]; then
    docker rm -f soak-collector soak-ch soak-pg >/dev/null 2>&1 || true
    docker volume rm soak-wal soak-ch-data >/dev/null 2>&1 || true
    docker network rm $NET >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

ch() { docker exec soak-ch clickhouse-client -u helios --password helios_dev -q "$1"; }

cleanup
mkdir -p "$OUT"
echo "== setup: throwaway stores, migrations, the collector from $IMAGE"
docker network create $NET >/dev/null
docker volume create soak-wal >/dev/null
docker volume create soak-ch-data >/dev/null
# On a volume, not tmpfs: hours of telemetry would otherwise sit in the RAM
# the soak is trying to measure.
docker run -d --name soak-ch --network $NET -e CLICKHOUSE_USER=helios -e CLICKHOUSE_PASSWORD=helios_dev \
  -e CLICKHOUSE_DB=helios -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 -v soak-ch-data:/var/lib/clickhouse "$CH_IMAGE" >/dev/null
docker run -d --name soak-pg --network $NET -e POSTGRES_USER=helios -e POSTGRES_PASSWORD=helios_dev \
  -e POSTGRES_DB=helios --tmpfs /var/lib/postgresql/data "$PG_IMAGE" >/dev/null
for _ in $(seq 1 60); do ch "SELECT 1" >/dev/null 2>&1 && break; sleep 2; done
for _ in $(seq 1 30); do docker exec soak-pg pg_isready -U helios >/dev/null 2>&1 && break; sleep 1; done
ENV=(-e HELIOS_CLICKHOUSE_ADDR=soak-ch:9000 -e HELIOS_POSTGRES_HOST=soak-pg -e HELIOS_POSTGRES_PORT=5432)
docker run --rm --network $NET "${ENV[@]}" "$IMAGE" /usr/local/bin/helios migrate >/dev/null
# The volume is mounted over the image's data directory so it takes that
# directory's owner, the unprivileged user the collector runs as.
docker run -d --name soak-collector --network $NET -p "127.0.0.1:$PORT:4318" -p "127.0.0.1:$PPROF_PORT:6060" \
  -v soak-wal:/var/lib/helios "${ENV[@]}" -e HELIOS_WAL_DIR=/var/lib/helios/wal -e HELIOS_AUTH_ENABLED=false \
  -e HELIOS_PPROF_ADDR=:6060 "$IMAGE" /usr/local/bin/helios-collector >/dev/null
for _ in $(seq 1 30); do curl -sf "$URL/health" >/dev/null && break; sleep 1; done
curl -sf "$URL/health" >/dev/null || { echo "collector did not start"; docker logs soak-collector | tail; exit 1; }

echo "== soak: $RATE traces/s ($((RATE * 7)) spans/s, $((RATE * 3)) logs/s) for ${SECONDS_TOTAL}s, sampled every ${INTERVAL}s"
echo "   samples: $OUT/samples.csv"
# sent.json is rewritten every minute: a run killed part way still has its count.
python3 "$ROOT/scripts/lib/soak-load.py" "$URL" "$PREFIX" "$RATE" "$SECONDS_TOTAL" "$OUT/sent.json" &
LOADER=$!

mib() { # "123.4MiB / 7.6GiB" -> 123.4
  awk -v v="${1%% *}" 'BEGIN { n = v + 0; if (v ~ /GiB/) n *= 1024; else if (v ~ /KiB/) n /= 1024; else if (v ~ /[0-9]B$/) n /= 1048576; printf "%.1f", n }'
}
sample() {
  local stats heap gor parts chmem
  stats=$(docker stats --no-stream --format '{{.Name}} {{.MemUsage}} {{.CPUPerc}}' soak-collector soak-ch)
  heap=$(curl -sf "127.0.0.1:$PPROF_PORT/debug/pprof/heap?debug=1" | awk '/^# HeapInuse = /{print int($4/1048576)}')
  gor=$(curl -sf "127.0.0.1:$PPROF_PORT/debug/pprof/goroutine?debug=1" | awk 'NR==1{print $4}')
  parts=$(ch "SELECT count() FROM system.parts WHERE active AND database='helios'")
  chmem=$(ch "SELECT intDiv(value, 1048576) FROM system.metrics WHERE metric='MemoryTracking'")
  echo "$(date -u +%FT%TZ),$(( $(date +%s) - BEGAN )),$(mib "$(echo "$stats" | awk '$1=="soak-collector"{print $2}')"),$(echo "$stats" | awk '$1=="soak-collector"{print $NF}'),${heap:-},${gor:-},$(mib "$(echo "$stats" | awk '$1=="soak-ch"{print $2}')"),$(echo "$stats" | awk '$1=="soak-ch"{print $NF}'),$chmem,$parts,$(docker inspect -f '{{.RestartCount}}' soak-collector)"
}
echo "at,elapsed_s,collector_rss_mib,collector_cpu,heap_inuse_mib,goroutines,ch_rss_mib,ch_cpu,ch_tracked_mib,ch_active_parts,collector_restarts" >"$OUT/samples.csv"
BEGAN=$(date +%s)
while kill -0 "$LOADER" 2>/dev/null; do
  sample >>"$OUT/samples.csv"
  for _ in $(seq 1 "$INTERVAL"); do kill -0 "$LOADER" 2>/dev/null || break; sleep 1; done
done
wait "$LOADER" || true
LOADER=
echo "== drain: waiting for the last batches"
sleep 30
sample >>"$OUT/samples.csv"

# --- verdict ----------------------------------------------------------------
FAILED=0
check() { # name want got
  if [ "$2" = "$3" ]; then echo "  ok    $1: $3"; else echo "  FAIL  $1: want $2, got $3"; FAILED=1; fi
}
SENT=$(cat "$OUT/sent.json")
echo "loader: $SENT"
check "loader ran to the end" True "$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["done"])' "$SENT")"
want_spans=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["spans"])' "$SENT")
want_logs=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["logs"])' "$SENT")
svc="service_name IN ('soak-web','soak-api','soak-worker')"
check "spans stored, unique" "$want_spans	$want_spans" "$(ch "SELECT count(), uniqExact(span_id) FROM helios.spans WHERE $svc")"
check "log lines stored" "$want_logs" "$(ch "SELECT count() FROM helios.logs WHERE $svc")"
# The collector's own ledger, summed over every pipeline stats line it wrote.
ledger=$(docker logs soak-collector 2>&1 | grep 'msg="pipeline stats"' | grep -oE '(dropped|lost|wal_corrupt)=[0-9]+' | awk -F= '{s+=$2} END {print s+0}')
check "dropped + lost + wal_corrupt in the collector's log" 0 "$ledger"
check "collector restarts" 0 "$(docker inspect -f '{{.RestartCount}}' soak-collector)"

echo "growth, median of the first quarter -> median of the last (for a person to judge):"
python3 - "$OUT/samples.csv" <<'PY' | tee "$OUT/growth.txt"
import csv, statistics, sys
rows = list(csv.DictReader(open(sys.argv[1])))
q = max(1, len(rows) // 4)
for col in ["collector_rss_mib", "heap_inuse_mib", "goroutines", "ch_rss_mib", "ch_tracked_mib", "ch_active_parts"]:
    vals = [float(r[col]) for r in rows if r[col]]
    if len(vals) < 2:
        print(f"  {col}: not enough samples"); continue
    a, b = statistics.median(vals[:q]), statistics.median(vals[-q:])
    print(f"  {col}: {a:g} -> {b:g} (max {max(vals):g})")
PY

{ echo "loader: $SENT"; [ $FAILED -eq 0 ] && echo "verdict: held" || echo "verdict: FAILED"; } >"$OUT/summary.txt"
if [ $FAILED -ne 0 ]; then echo "soak: FAILED"; exit 1; fi
echo "soak: every record stored once; see $OUT"
