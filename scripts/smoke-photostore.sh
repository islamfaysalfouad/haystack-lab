#!/usr/bin/env bash
# Quick manual test of the photostore. Usage: ./scripts/smoke-photostore.sh [base_url]
set -euo pipefail
BASE="${1:-http://localhost:8081}"
TMP="$(mktemp)"; trap 'rm -f "$TMP"' EXIT
head -c 2048 /dev/urandom > "$TMP"

echo "== upload";           curl -s -o /dev/null -w "%{http_code}\n" -X PUT --data-binary @"$TMP" "$BASE/photos/demo1"
echo "== 1st read (MISS)";  curl -s -D - -o /dev/null "$BASE/photos/demo1" | grep -i -E '^(HTTP|x-cache)'
echo "== 2nd read (HIT)";   curl -s -D - -o /dev/null "$BASE/photos/demo1" | grep -i -E '^(HTTP|x-cache)'
echo "== stats";            curl -s "$BASE/stats"
echo "== delete";           curl -s -o /dev/null -w "%{http_code}\n" -X DELETE "$BASE/photos/demo1"
echo "== read deleted";     curl -s -o /dev/null -w "%{http_code}\n" "$BASE/photos/demo1"
