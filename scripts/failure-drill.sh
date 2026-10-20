#!/usr/bin/env bash
# The ingest failure drill: a throwaway ClickHouse, PostgreSQL and collector,
# traffic sent while each dependency fails, and an exact count of what was
# stored. Nothing here touches the stack in docker-compose.yml — every
# container and volume is named drill-* and removed at the end.
#
#   make failure-drill            (needs docker and python3; ~3 minutes)
#
# Each scenario prints what it expects and what it found, and the script fails
# on the first that does not hold. The expectations are the delivery
# semantics in docs/operations.md ("Ingest buffering").
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
NET=drill-net
CH_IMAGE=${CH_IMAGE:-clickhouse/clickhouse-server:24.8-alpine}
PG_IMAGE=${PG_IMAGE:-postgres:17-alpine}
GO_IMAGE=${GO_IMAGE:-golang:1.26-alpine}
PORT=${DRILL_PORT:-14318}
URL=http://127.0.0.1:$PORT
RING=100
LOAD="python3 $ROOT/scripts/lib/otlp-load.py $URL"
FAILED=0

cleanup() {
  docker rm -f drill-collector drill-ch drill-pg >/dev/null 2>&1 || true
  docker volume rm drill-wal >/dev/null 2>&1 || true
  docker network rm $NET >/dev/null 2>&1 || true
}
trap cleanup EXIT

ch() { docker exec drill-ch clickhouse-client -u helios --password helios_dev -q "$1"; }
stored() { ch "SELECT count(), uniqExact(span_id) FROM helios.spans WHERE service_name='$1'"; }
rolled() { ch "SELECT sum(calls) FROM helios.service_ops_1m WHERE service_name='$1'"; }

check() { # name want got
  if [ "$2" = "$3" ]; then echo "  ok    $1: $3"; else echo "  FAIL  $1: want $2, got $3"; FAILED=1; fi
}

start_collector() {
  docker run -d --name drill-collector --network $NET -p "127.0.0.1:$PORT:4318" \
    -v "$ROOT/bin/helios-collector:/helios-collector:ro" -v drill-wal:/wal \
    -e HELIOS_CLICKHOUSE_ADDR=drill-ch:9000 -e HELIOS_POSTGRES_HOST=drill-pg -e HELIOS_POSTGRES_PORT=5432 \
    -e HELIOS_WAL_DIR=/wal -e HELIOS_AUTH_ENABLED=false -e HELIOS_RING_BUFFER_SIZE=$RING \
    -e HELIOS_BATCH_FLUSH_TIMEOUT=10s alpine:3.20 /helios-collector >/dev/null
  for _ in $(seq 1 30); do curl -sf "$URL/health" >/dev/null && return; sleep 1; done
  echo "collector did not start"; docker logs drill-collector | tail; exit 1
}

cleanup
echo "== setup: throwaway stores, migrations, a collector built from this checkout"
docker network create $NET >/dev/null
docker volume create drill-wal >/dev/null
docker run -d --name drill-ch --network $NET -e CLICKHOUSE_USER=helios -e CLICKHOUSE_PASSWORD=helios_dev \
  -e CLICKHOUSE_DB=helios -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 --tmpfs /var/lib/clickhouse "$CH_IMAGE" >/dev/null
docker run -d --name drill-pg --network $NET -e POSTGRES_USER=helios -e POSTGRES_PASSWORD=helios_dev \
  -e POSTGRES_DB=helios --tmpfs /var/lib/postgresql/data "$PG_IMAGE" >/dev/null
for _ in $(seq 1 60); do ch "SELECT 1" >/dev/null 2>&1 && break; sleep 2; done
docker run --rm --network $NET -v "$ROOT:/src" -w /src -e CGO_ENABLED=0 \
  -e HELIOS_CLICKHOUSE_ADDR=drill-ch:9000 -e HELIOS_POSTGRES_HOST=drill-pg -e HELIOS_POSTGRES_PORT=5432 \
  -v helios-gocache:/root/.cache -v helios-gomod:/go/pkg/mod "$GO_IMAGE" \
  sh -c 'go build -o bin/helios-collector ./cmd/helios-collector && go run ./cmd/helios migrate' >/dev/null
start_collector

echo "== 1. ClickHouse stops answering mid-ingest, then comes back"
echo "   expect: every span stored once, counted once"
$LOAD drill-1 1000 20 0.05 0 >/dev/null &
sleep 1.5; docker pause drill-ch >/dev/null; sleep 20; docker unpause drill-ch >/dev/null
wait; sleep 15
check "stored, unique" "1000	1000" "$(stored drill-1)"
check "rolled up" "1000" "$(rolled drill-1)"

echo "== 2. the collector is SIGKILLed while ClickHouse is down"
echo "   expect: everything except the ring buffer ($RING spans) survives in the WAL; nothing twice"
docker pause drill-ch >/dev/null
$LOAD drill-2 2000 50 0.01 100000 >/dev/null
sleep 15   # past HELIOS_BATCH_FLUSH_TIMEOUT: the hung insert's batch is on disk now
docker kill -s KILL drill-collector >/dev/null; docker rm drill-collector >/dev/null
docker unpause drill-ch >/dev/null
start_collector; sleep 25
check "stored, unique" "$((2000 - RING))	$((2000 - RING))" "$(stored drill-2)"
check "rolled up" "$((2000 - RING))" "$(rolled drill-2)"

echo "== 3. PostgreSQL is down"
echo "   expect: ingest does not depend on it"
docker pause drill-pg >/dev/null
$LOAD drill-3 500 50 0.01 300000 >/dev/null; sleep 6
check "stored while postgres was down" "500	500" "$(stored drill-3)"
docker unpause drill-pg >/dev/null

echo "== 4. malformed and oversized payloads"
echo "   expect: 400 for bytes that are not OTLP, partial success for spans without ids, 413 past the size cap"
check "garbage protobuf" 400 "$(head -c 64 /dev/urandom | curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/x-protobuf' --data-binary @- "$URL/v1/traces")"
check "span without ids" '"rejectedSpans":"1"' "$(curl -s -H 'Content-Type: application/json' --data '{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"zz"}]}]}]}' "$URL/v1/traces" | grep -o '"rejectedSpans":"1"')"
check "20 MB body" 413 "$(head -c 20000000 /dev/zero | curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/x-protobuf' --data-binary @- "$URL/v1/traces")"

echo "== 5. graceful stop with ClickHouse down"
echo "   expect: SIGTERM drains to the WAL; nothing lost, nothing twice"
docker pause drill-ch >/dev/null
$LOAD drill-5 1000 50 0.01 400000 >/dev/null
docker stop -t 45 drill-collector >/dev/null; docker rm drill-collector >/dev/null
docker unpause drill-ch >/dev/null
start_collector; sleep 25
check "stored, unique" "1000	1000" "$(stored drill-5)"

if [ $FAILED -ne 0 ]; then echo "failure drill: FAILED"; exit 1; fi
echo "failure drill: all scenarios held"
