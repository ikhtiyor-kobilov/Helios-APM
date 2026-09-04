#!/usr/bin/env sh
# End-to-end check of the log and metric pillars.
#
# Sends one OTLP/JSON log record and one metric point to the collector, waits
# for the batcher, then reads both back through the API. It exists because the
# two pillars have four moving parts each — receiver, pipeline, ClickHouse
# writer, query — and a unit test proves none of the joins between them.
#
# Usage: scripts/signals-smoke.sh <otlp-http-base> <api-base> [ingest-key]
set -eu

OTLP="${1:?otlp http base, e.g. http://127.0.0.1:4318}"
API="${2:?api base, e.g. http://127.0.0.1:8080/api/v1}"
KEY="${3:-}"

NOW_NS=$(date +%s)000000000
MARK="signals-smoke $(date +%s)"
SERVICE="signals-smoke"

auth() {
  if [ -n "$KEY" ]; then printf '%s' "-HX-Helios-Key: $KEY"; fi
}

post() {
  path="$1"
  body="$2"
  if [ -n "$KEY" ]; then
    curl -sS -o /dev/null -w '%{http_code}' -X POST "$OTLP$path" \
      -H 'Content-Type: application/json' -H "X-Helios-Key: $KEY" -d "$body"
  else
    curl -sS -o /dev/null -w '%{http_code}' -X POST "$OTLP$path" \
      -H 'Content-Type: application/json' -d "$body"
  fi
}

logs_body=$(cat <<JSON
{"resourceLogs":[{"resource":{"attributes":[
  {"key":"service.name","value":{"stringValue":"$SERVICE"}},
  {"key":"deployment.environment","value":{"stringValue":"production"}}]},
 "scopeLogs":[{"scope":{"name":"scripts/signals-smoke"},"logRecords":[
  {"timeUnixNano":"$NOW_NS","observedTimeUnixNano":"$NOW_NS",
   "severityNumber":17,"severityText":"ERROR",
   "body":{"stringValue":"$MARK failed after 42 attempts"},
   "attributes":[{"key":"check","value":{"stringValue":"smoke"}}]}]}]}]}
JSON
)

metrics_body=$(cat <<JSON
{"resourceMetrics":[{"resource":{"attributes":[
  {"key":"service.name","value":{"stringValue":"$SERVICE"}}]},
 "scopeMetrics":[{"scope":{"name":"scripts/signals-smoke"},"metrics":[
  {"name":"signals.smoke.gauge","unit":"1","gauge":{"dataPoints":[
   {"timeUnixNano":"$NOW_NS","asDouble":1.5,
    "attributes":[{"key":"host.name","value":{"stringValue":"smoke-1"}}]}]}}]}]}]}
JSON
)

printf '%-28s %s\n' "POST /v1/logs" "$(post /v1/logs "$logs_body")"
printf '%-28s %s\n' "POST /v1/metrics" "$(post /v1/metrics "$metrics_body")"

# The batcher flushes on HELIOS_BATCH_MAX_DELAY, which is ten seconds by
# default; anything shorter here would report a working pipeline as broken.
echo "waiting for the batchers to flush..."
sleep 15

FROM=$(date -u -d '-10 minutes' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v-10M +%Y-%m-%dT%H:%M:%SZ)
TO=$(date -u -d '+1 minute' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v+1M +%Y-%m-%dT%H:%M:%SZ)

printf '%-28s %s\n' "GET /logs" \
  "$(curl -sS -b "${SMOKE_JAR:-/dev/null}" "$API/logs?service=$SERVICE&from=$FROM&to=$TO&limit=5" | head -c 400)"
printf '%-28s %s\n' "GET /logs/patterns" \
  "$(curl -sS -b "${SMOKE_JAR:-/dev/null}" "$API/logs/patterns?service=$SERVICE&from=$FROM&to=$TO" | head -c 400)"
printf '%-28s %s\n' "GET /metrics/names" \
  "$(curl -sS -b "${SMOKE_JAR:-/dev/null}" "$API/metrics/names?q=signals" | head -c 200)"
printf '%-28s %s\n' "GET /metrics/query" \
  "$(curl -sS -b "${SMOKE_JAR:-/dev/null}" "$API/metrics/query?name=signals.smoke.gauge&from=$FROM&to=$TO&step=60" | head -c 400)"
