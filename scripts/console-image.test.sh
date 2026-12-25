#!/bin/sh
# Drives the console image (web/console/Dockerfile) against a stub API on a
# throwaway network: the caching and security headers the browser relies on,
# the SPA fallback, the /api/ proxy and what it tells the API about the client,
# and what happens while the API is away and after it comes back elsewhere.
#
#   make console-image-test                        builds the image first
#   CONSOLE_IMAGE=sirius-console:local sh scripts/console-image.test.sh
set -u

IMAGE=${CONSOLE_IMAGE:-sirius-console:test}
# The stub is the same nginx the console ships on, so the test needs no image
# the console build has not already pulled.
STUB_IMAGE=${CONSOLE_STUB_IMAGE:-nginxinc/nginx-unprivileged:1.30-alpine}
NET=sirius-console-test-$$
PORT=${CONSOLE_TEST_PORT:-18981}
# Where the published port is bound, and where this script reaches it. Both
# are the local host, except in CI with a remote daemon (docker:dind), where
# the port is on the daemon's host.
BIND=${CONSOLE_TEST_BIND:-127.0.0.1}
BASE=http://${CONSOLE_TEST_HOST:-127.0.0.1}:$PORT
WORK=$(mktemp -d)

cleanup() {
  docker rm -f "$NET-console" "$NET-api" "$NET-filler" >/dev/null 2>&1
  docker network rm "$NET" >/dev/null 2>&1
  rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

FAILED=0
check() { [ "$1" = "$2" ] && echo "ok   $3" || { echo "FAIL $3: got '$1' want '$2'"; FAILED=1; }; }
has() { case "$1" in *"$2"*) echo "ok   $3" ;; *) echo "FAIL $3: '$2' not in '$1'"; FAILED=1 ;; esac; }

status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
header() { # name curl-args...
  name=$1; shift
  curl -s -o /dev/null -D - "$@" | tr -d '\r' | awk -v n="$name" 'tolower($0) ~ "^"tolower(n)":" {sub(/^[^:]*: */,""); print; exit}'
}
wait_for() { # url want
  for _ in $(seq 1 40); do [ "$(status "$1")" = "$2" ] && return 0; sleep 0.5; done
  return 1
}

# The stub answers every /api/ path with what it was told, so the test can
# read the forwarded headers back. The network alias is the name the console
# resolves: `api`, as on every real deployment.
cat >"$WORK/stub.conf" <<'EOF'
server {
    listen 8080;
    # Padded past gzip_min_length, so "not compressed" is a decision the
    # console made and not a size it skipped.
    location /api/v1/stream {
        add_header X-Accel-Buffering no;
        default_type text/event-stream;
        return 200 ": heartbeat ................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................\n\n";
    }
    location / {
        add_header X-Seen-XFF "$http_x_forwarded_for" always;
        add_header X-Seen-Host "$http_host" always;
        add_header X-Seen-Proto "$http_x_forwarded_proto" always;
        add_header X-Seen-Uri "$request_uri" always;
        default_type application/json;
        return 200 '{"status":"ok"}';
    }
}
EOF
#
# Copied in rather than bind-mounted: in CI the daemon is docker:dind, which
# cannot see this script's files, and a bind mount of a path it does not have
# is an empty directory where nginx expects a file.
start_stub() {
  docker create --name "$NET-api" --network "$NET" --network-alias api "$STUB_IMAGE" >/dev/null
  docker cp "$WORK/stub.conf" "$NET-api:/etc/nginx/conf.d/default.conf" >/dev/null
  docker start "$NET-api" >/dev/null
}

docker network create "$NET" >/dev/null

# The console first and the API not at all: it must come up without it. A
# proxy that resolves its upstream once, at start, refuses to boot here.
# Hardened as docker-compose.yml runs it, so a write the image needs at run
# time fails here and not first in production.
docker run -d --name "$NET-console" --network "$NET" -p "$BIND:$PORT:8081" \
  --read-only --tmpfs /tmp:uid=101,gid=101,mode=0755 \
  --tmpfs /etc/nginx/conf.d:uid=101,gid=101,mode=0755 \
  --cap-drop ALL --security-opt no-new-privileges:true \
  -e SIRIUS_API_UPSTREAM=api:8080 "$IMAGE" >/dev/null
if ! wait_for "$BASE/healthz" 200; then
  echo "FAIL the console did not start without its API"
  docker logs "$NET-console" 2>&1 | tail -20
  exit 1
fi
echo "ok   starts before the API exists"

check "$(docker exec "$NET-console" id -u)" 101 "runs as the unprivileged nginx user"
check "$(header Server "$BASE/")" nginx "Server header carries no version"

# --- the app ---------------------------------------------------------------

check "$(status "$BASE/")" 200 "GET / serves the app"
has "$(header Content-Type "$BASE/")" "text/html" "the app is HTML"
check "$(header Cache-Control "$BASE/")" no-cache "the document is revalidated on every load"
check "$(status "$BASE/services/checkout?tab=errors")" 200 "a deep link falls back to the app"
has "$(curl -s "$BASE/services/checkout")" '<div id="root">' "the fallback is the app's document"
check "$(header Cache-Control "$BASE/services/checkout")" no-cache "the fallback is never cached either"

csp=$(header Content-Security-Policy "$BASE/")
has "$csp" "script-src 'self'" "CSP forbids foreign and inline script"
has "$csp" "frame-ancestors 'none'" "CSP forbids framing"
check "$(header X-Frame-Options "$BASE/")" DENY "X-Frame-Options DENY"
check "$(header X-Content-Type-Options "$BASE/")" nosniff "nosniff"
check "$(header Referrer-Policy "$BASE/")" same-origin "Referrer-Policy same-origin"
check "$(header Cross-Origin-Opener-Policy "$BASE/")" same-origin "COOP same-origin"
has "$(header Permissions-Policy "$BASE/")" "camera=()" "Permissions-Policy denies devices"

asset=$(curl -s "$BASE/" | grep -o '/assets/[^"]*\.js' | head -1)
if [ -n "$asset" ]; then
  check "$(status "$BASE$asset")" 200 "the entry bundle is served"
  has "$(header Content-Type "$BASE$asset")" "javascript" "a bundle is JavaScript"
  check "$(header Cache-Control "$BASE$asset")" "public, max-age=31536000, immutable" "a hashed bundle is cached forever"
  check "$(header X-Content-Type-Options "$BASE$asset")" nosniff "a bundle carries the security headers too"
  has "$(header Content-Encoding -H 'Accept-Encoding: gzip' "$BASE$asset")" gzip "a bundle is compressed"
else
  echo "FAIL the document names no /assets/*.js bundle"; FAILED=1
fi
check "$(status "$BASE/assets/gone-0000.js")" 404 "a stale bundle is a 404, not the document"
check "$(status "$BASE/assets/")" 404 "the assets directory is not listed"
check "$(header Cache-Control "$BASE/favicon.svg")" no-cache "an unhashed file is revalidated"
check "$(status -X POST "$BASE/")" 405 "the app answers GET and HEAD only"
check "$(status -I "$BASE/")" 200 "HEAD is allowed"

# --- the API, while it is missing ------------------------------------------

check "$(status "$BASE/api/v1/health")" 503 "an absent API is a 503"
has "$(curl -s "$BASE/api/v1/health")" '"code":"api_unavailable"' "in the API's own error shape"
has "$(header Content-Type "$BASE/api/v1/health")" "application/json" "as JSON"

# --- the API ---------------------------------------------------------------

start_stub
wait_for "$BASE/api/v1/health" 200 || { echo "FAIL the proxy never found the API that appeared"; FAILED=1; }
echo "ok   picks up an API that starts after it"

check "$(header X-Seen-Uri "$BASE/api/v1/services?env=prod&limit=5")" "/api/v1/services?env=prod&limit=5" "path and query reach the API unchanged"
check "$(status "$BASE/api")" 200 "bare /api is proxied too"
check "$(status -X POST -d '{}' "$BASE/api/v1/auth/login")" 200 "writes reach the API"

# The token in an invitation link is the credential: the page and the API call
# are both logged, and neither may write it down.
status "$BASE/invitations/secret-invite" >/dev/null
status "$BASE/api/v1/invitations/secret-invite?x=1" >/dev/null
check "$(docker logs "$NET-console" 2>&1 | grep -c 'secret-invite')" 0 "an invitation's token stays out of the log"
check "$(docker logs "$NET-console" 2>&1 | grep -c 'invitations/\[token\]')" 2 "the rest of its path is logged"
check "$(header X-Seen-Host -H 'Host: apm.example.com:8443' "$BASE/api/v1/health")" "apm.example.com:8443" "Host reaches the API with its port"
check "$(header X-Seen-Proto "$BASE/api/v1/health")" http "X-Forwarded-Proto defaults to this hop's scheme"
check "$(header X-Seen-Proto -H 'X-Forwarded-Proto: https' "$BASE/api/v1/health")" https "an outer proxy's X-Forwarded-Proto is kept"

# Appended, never replaced: the API reads the list from the right and stops at
# the first hop it does not trust, so a value a client wrote stays on the left
# where it cannot be mistaken for the client.
xff=$(header X-Seen-XFF -H 'X-Forwarded-For: 203.0.113.9' "$BASE/api/v1/health")
has "$xff" "203.0.113.9, " "X-Forwarded-For is appended to, not overwritten"
check "$(header X-Seen-XFF "$BASE/api/v1/health" | grep -c ',')" 0 "a direct client is the only hop"
# nginx consumes X-Accel-Buffering itself, so what reaches the client is the
# stream type and no compression: a gzip stage would hold events back.
has "$(header Content-Type "$BASE/api/v1/stream")" "text/event-stream" "a live view arrives as a stream"
check "$(header Content-Encoding -H 'Accept-Encoding: gzip' "$BASE/api/v1/stream")" "" "a live view is never compressed"
check "$(header Content-Security-Policy "$BASE/api/v1/health")" "" "API responses are not given the document's CSP"

# --- the API, moved --------------------------------------------------------

# A recreated container comes back on another address. The proxy must follow
# the name, not hold the address it saw first.
docker rm -f "$NET-api" >/dev/null
docker run -d --name "$NET-filler" --network "$NET" "$STUB_IMAGE" >/dev/null 2>&1
start_stub
docker rm -f "$NET-filler" >/dev/null 2>&1
wait_for "$BASE/api/v1/health" 200 && echo "ok   follows the API to its new address" \
  || { echo "FAIL still proxying to the API's old address"; FAILED=1; }

exit $FAILED
