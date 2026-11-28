#!/usr/bin/env bash
# Measures read latency for every cache state, plus warm throughput. Run from the repo root in WSL
# while the system is up (make up):   bash loadtest/run.sh [photos] [size_kb]
# Everything is driven from the edge machine, so the numbers are server-side (no home-internet noise).
set -euo pipefail

export AWS_PROFILE="${AWS_PROFILE:-haystack}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TF="$ROOT/infra/terraform"
KEY="${KEY:-$HOME/.ssh/haystack-key.pem}"
SSH_OPTS="-i $KEY -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10"
N="${1:-30}"
SIZE_KB="${2:-200}"

EDGE="$(terraform -chdir="$TF" output -raw edge_public_ip)"
APP="$(terraform -chdir="$TF" output -raw app_public_ip)"
DATA="$(terraform -chdir="$TF" output -raw data_public_ip)"
# shellcheck disable=SC2086
on() { local host="$1"; shift; ssh $SSH_OPTS "ubuntu@$host" "$@"; }

OUT="$ROOT/loadtest/results"; mkdir -p "$OUT"
REPORT="$OUT/$(date +%Y%m%d-%H%M%S).txt"
exec > >(tee "$REPORT") 2>&1

echo "Haystack load test: $N photos of ~${SIZE_KB} KB, via NGINX on $EDGE"
# shellcheck disable=SC2086
scp $SSH_OPTS -q "$ROOT/loadtest/seed.py" "$ROOT/loadtest/analyze.py" "$ROOT/loadtest/k6-read.js" "ubuntu@$EDGE:~/"

flush_dir()   { on "$APP"  'docker exec compose-redis-dir-1 redis-cli FLUSHALL' >/dev/null; }
flush_photo() { on "$DATA" 'docker exec compose-redis-photo-1 redis-cli FLUSHALL' >/dev/null; }

# phase <label> : read every photo once, then print stats from the NGINX log of just this phase.
phase() {
  local label="$1" rounds="${2:-1}" t0
  t0="$(on "$EDGE" 'date -u +%Y-%m-%dT%H:%M:%S.%NZ')"
  on "$EDGE" "python3 seed.py read http://localhost $rounds" >/dev/null
  on "$EDGE" "docker logs --since $t0 compose-nginx-1 2>&1" | python3 "$ROOT/loadtest/analyze.py" "$label"
}

echo "-- seeding"
on "$EDGE" "python3 seed.py seed http://localhost $N $SIZE_KB"

flush_dir; flush_photo
phase "1. COLD: both caches empty (MongoDB + disk)"
flush_photo
phase "2. directory cached, photo cache empty (disk read)"
flush_dir
phase "3. directory cache empty (MongoDB), photo cached"
phase "4. WARM: both caches hot (3 rounds)" 3

# Cache kill-switch for the "no cache" experiment: a Redis with maxmemory 1 byte accepts no writes,
# so every read falls through to MongoDB / disk (the services are fail-open, they just log a warning).
cache_off() {
  on "$APP"  'docker exec compose-redis-dir-1 redis-cli CONFIG SET maxmemory 1 >/dev/null && docker exec compose-redis-dir-1 redis-cli FLUSHALL >/dev/null'
  on "$DATA" 'docker exec compose-redis-photo-1 redis-cli CONFIG SET maxmemory 1 >/dev/null && docker exec compose-redis-photo-1 redis-cli FLUSHALL >/dev/null'
}
cache_on() {   # always restore, even if the script stops half way
  on "$APP"  'docker exec compose-redis-dir-1 redis-cli CONFIG SET maxmemory 0 >/dev/null' || true
  on "$DATA" 'docker exec compose-redis-photo-1 redis-cli CONFIG SET maxmemory 0 >/dev/null' || true
}
trap cache_on EXIT

# k6run <label> : 50 virtual users for 30 s on the seeded photos, then the NGINX view of the same window.
k6run() {
  local label="$1" ids t0
  ids="$(on "$EDGE" 'cat ids.json')"
  t0="$(on "$EDGE" 'date -u +%Y-%m-%dT%H:%M:%S.%NZ')"
  on "$EDGE" "docker run --rm --network host -i -e IDS='$ids' grafana/k6 run --quiet - < k6-read.js" 2>&1 \
    | grep -E "http_reqs|http_req_duration\.|http_req_failed\.|checks_failed|thresholds|✓|✗" || true
  on "$EDGE" "docker logs --since $t0 compose-nginx-1 2>&1" | python3 "$ROOT/loadtest/analyze.py" "NGINX view: $label"
}

echo
echo "== 5. NO CACHE under load: Redis disabled, 50 virtual users for 30 s (k6)"
cache_off
k6run "no cache"
cache_on

echo
echo "== 6. WARM under load: caches on, 50 virtual users for 30 s (k6)"
flush_dir; flush_photo
on "$EDGE" "python3 seed.py read http://localhost 1" >/dev/null   # warm both caches first
k6run "warm"

echo
echo "-- cleaning up the test photos"
on "$EDGE" "python3 seed.py clean http://localhost"
echo "Report saved: $REPORT"
