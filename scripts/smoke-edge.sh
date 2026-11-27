#!/usr/bin/env bash
# Tests the EDGE (NGINX) behaviour. Run after smoke-api.sh passes.
# Usage: bash scripts/smoke-edge.sh [base_url]
set -uo pipefail
BASE="${1:-http://localhost:8080}"
pass=0; fail=0
check() { # name expected actual
  if [ "$2" = "$3" ]; then echo "PASS  $1 ($3)"; pass=$((pass+1)); else echo "FAIL  $1 (expected $2, got $3)"; fail=$((fail+1)); fi
}
code() { curl -s -o /dev/null -w "%{http_code}" "$@"; }

check "web page served by nginx"            200 "$(code $BASE/)"
check "nginx health"                        200 "$(code $BASE/healthz)"
check "whole chain ready (api+mongo+store)" 200 "$(code $BASE/readyz)"
check "unknown path"                        404 "$(code $BASE/does-not-exist)"
check "non-image rejected by api"           415 "$(code -X POST --data-binary 'just text' $BASE/photos)"
check "12MB upload rejected by nginx"       413 "$( (printf '\x89PNG\r\n\x1a\n'; head -c 12000000 /dev/zero) | curl -s -o /dev/null -w '%{http_code}' -X POST --data-binary @- $BASE/photos)"

TMP="$(mktemp)"; trap 'rm -f "$TMP"' EXIT
echo 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==' | base64 -d > "$TMP"
RESP=$(curl -s -F file=@"$TMP" $BASE/photos)
ID=$(echo "$RESP" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
check "browser-style multipart upload"      true "$([ -n "$ID" ] && echo true || echo false)"
check "read photo through nginx"            200 "$(code $BASE/photos/$ID)"
check "edge header present"                 true "$(curl -s -D - -o /dev/null $BASE/photos/$ID | grep -qi '^x-edge:' && echo true || echo false)"
check "cleanup"                             204 "$(code -X DELETE $BASE/photos/$ID)"
echo; echo "Last access-log lines (look for dir_cache / photo_cache):"
case "$BASE" in *localhost*|*127.0.0.1*) docker compose -f deploy/compose/local.yml logs --no-log-prefix --tail 3 nginx 2>/dev/null || true ;; *) echo "(remote target: read the log on the edge machine)" ;; esac
echo; echo "passed=$pass failed=$fail"; [ "$fail" -eq 0 ]
