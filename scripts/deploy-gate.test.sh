#!/bin/sh
# Drives deploy-gate.sh against a one-shot fake HELIOS (python3 http.server):
# every exit code a pipeline acts on, and which way each failure opens.
#   make test-scripts
set -u
SCRIPT="$(dirname "$0")/deploy-gate.sh"
run() { # status body env...
  status=$1; body=$2; shift 2
  python3 -c "
import http.server,sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response($status); self.end_headers(); self.wfile.write(b'''$body''')
    def log_message(self,*a): pass
http.server.HTTPServer(('127.0.0.1',18977),H).handle_request()" &
  sleep 0.4
  env "$@" HELIOS_URL=http://127.0.0.1:18977 sh $SCRIPT checkout production >/dev/null 2>&1
  code=$?; wait; echo $code
}
check() { [ "$1" = "$2" ] && echo "ok   $3" || { echo "FAIL $3: got $1 want $2"; FAILED=1; }; }
FAILED=0
check "$(run 200 '{"decision":"allow","reasons":[]}')" 0 "allow passes"
check "$(run 200 '{"decision":"block","reasons":["budget"]}')" 1 "block stops"
check "$(run 200 '{"decision":"block","reasons":[]}' HELIOS_GATE_OVERRIDE=hotfix)" 0 "override ships through a block"
check "$(run 200 '{"decision":"warn","reasons":[]}' HELIOS_GATE_STRICT=1)" 2 "strict warn stops"
check "$(run 401 '{"error":{}}')" 1 "a dead token fails, does not open"
check "$(run 403 '{"error":{}}')" 1 "a token without the permission fails"
check "$(run 503 '{"error":{}}')" 0 "HELIOS unavailable opens by default"
check "$(run 503 '{"error":{}}' HELIOS_GATE_FAIL_CLOSED=1)" 3 "unavailable stops when fail-closed"
check "$(HELIOS_URL=http://127.0.0.1:1 sh $SCRIPT checkout >/dev/null 2>&1; echo $?)" 0 "unreachable opens by default"
check "$(HELIOS_GATE_FAIL_CLOSED=1 HELIOS_URL=http://127.0.0.1:1 sh $SCRIPT checkout >/dev/null 2>&1; echo $?)" 3 "unreachable stops when fail-closed"
exit $FAILED
