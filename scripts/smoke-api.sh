#!/usr/bin/env bash
# End-to-end test through the API. Usage: bash scripts/smoke-api.sh [base_url]
set -euo pipefail
BASE="${1:-http://localhost:8080}"
TMP="$(mktemp)"; trap 'rm -f "$TMP"' EXIT
# a valid 1x1 PNG
echo 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==' | base64 -d > "$TMP"

echo "== readiness";            curl -s "$BASE/readyz"
echo "== upload";               RESP=$(curl -s -X POST --data-binary @"$TMP" "$BASE/photos?name=pixel.png"); echo "$RESP"
ID=$(echo "$RESP" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
echo "== read #1";              curl -s -D - -o /dev/null "$BASE/photos/$ID" | grep -i -E '^(HTTP|content-type|x-dir-cache|x-photo-cache)'
echo "== read #2 (cached)";     curl -s -D - -o /dev/null "$BASE/photos/$ID" | grep -i -E '^(HTTP|x-dir-cache|x-photo-cache)'
echo "== metadata";             curl -s "$BASE/photos/$ID/meta"
echo "== list";                 curl -s "$BASE/photos?limit=3"
echo "== reject non-image";     curl -s -o /dev/null -w "%{http_code}\n" -X POST --data-binary "just text" "$BASE/photos"
echo "== stats";                curl -s "$BASE/stats"
echo "== delete";               curl -s -o /dev/null -w "%{http_code}\n" -X DELETE "$BASE/photos/$ID"
echo "== read deleted";         curl -s -o /dev/null -w "%{http_code}\n" "$BASE/photos/$ID"
