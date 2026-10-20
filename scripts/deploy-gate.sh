#!/bin/sh
# Ask HELIOS whether a service may be deployed now, from its error budgets.
#
# Meant to be the step before the deploy in a pipeline. It is POSIX sh and
# needs only curl, because CI images are small; with jq present it prints the
# reasons one per line, without it the raw answer.
#
#   HELIOS_URL=https://apm.example HELIOS_TOKEN=... \
#     scripts/deploy-gate.sh checkout production [deploy|rollback]
#
# Exit codes: 0 allow (and warn, unless HELIOS_GATE_STRICT=1), 1 block or a
# mistake in the job itself (400, or 401/403 from a bad HELIOS_TOKEN), 2 warn
# under HELIOS_GATE_STRICT=1, 3 HELIOS unreachable under
# HELIOS_GATE_FAIL_CLOSED=1.
#
# HELIOS_GATE_OVERRIDE="<why>" ships through a block and says so in the job
# log. An override with a reason beats a gate people learn to delete.
#
# When HELIOS cannot be reached the gate opens by default: an observability
# outage must not become a deploy freeze, least of all when the deploy is the
# fix. HELIOS_GATE_FAIL_CLOSED=1 inverts that for teams that prefer it.
set -eu

SERVICE="${1:?usage: deploy-gate.sh <service> [env] [deploy|rollback]}"
ENVIRONMENT="${2:-}"
KIND="${3:-deploy}"
: "${HELIOS_URL:?HELIOS_URL is required}"

url="${HELIOS_URL%/}/api/v1/deploy-gate?service=${SERVICE}&kind=${KIND}"
[ -n "$ENVIRONMENT" ] && url="${url}&env=${ENVIRONMENT}"

set -- -sS --max-time "${HELIOS_GATE_TIMEOUT:-15}" -w '\n%{http_code}'
[ -n "${HELIOS_TOKEN:-}" ] && set -- "$@" -H "Authorization: Bearer ${HELIOS_TOKEN}"

if ! response=$(curl "$@" "$url" 2>&1); then
  echo "deploy-gate: HELIOS did not answer: $response" >&2
  [ "${HELIOS_GATE_FAIL_CLOSED:-0}" = 1 ] && exit 3
  echo "deploy-gate: letting the deploy through (set HELIOS_GATE_FAIL_CLOSED=1 to stop instead)" >&2
  exit 0
fi
status=$(printf '%s' "$response" | tail -n 1)
body=$(printf '%s' "$response" | sed '$d')

if [ "$status" != 200 ]; then
  echo "deploy-gate: HELIOS answered $status: $body" >&2
  # 400 is this job's own mistake (a typo in the kind, no service), and so are
  # 401 and 403 (a missing, revoked or under-privileged HELIOS_TOKEN): a
  # mistake should fail the first run rather than open the gate forever.
  case "$status" in 400 | 401 | 403) exit 1 ;; esac
  [ "${HELIOS_GATE_FAIL_CLOSED:-0}" = 1 ] && exit 3
  exit 0
fi

decision=$(printf '%s' "$body" | grep -o '"decision" *: *"[a-z]*"' | head -n 1 | sed 's/.*"\([a-z]*\)"$/\1/')
# The first "decision" in the body is the service's own: the struct writes it
# before the per-objective list.
echo "deploy-gate: ${SERVICE}${ENVIRONMENT:+ ($ENVIRONMENT)}: ${decision:-unknown}"
if command -v jq >/dev/null 2>&1; then
  printf '%s' "$body" | jq -r '.reasons[] | "  - " + .'
else
  printf '%s\n' "$body"
fi

case "$decision" in
  allow) exit 0 ;;
  warn)
    [ "${HELIOS_GATE_STRICT:-0}" = 1 ] && exit 2
    exit 0 ;;
  block)
    if [ -n "${HELIOS_GATE_OVERRIDE:-}" ]; then
      echo "deploy-gate: OVERRIDDEN: ${HELIOS_GATE_OVERRIDE}"
      exit 0
    fi
    echo "deploy-gate: blocked. Set HELIOS_GATE_OVERRIDE=\"<why>\" to ship anyway." >&2
    exit 1 ;;
  *)
    echo "deploy-gate: could not read a decision from HELIOS" >&2
    [ "${HELIOS_GATE_FAIL_CLOSED:-0}" = 1 ] && exit 3
    exit 0 ;;
esac
