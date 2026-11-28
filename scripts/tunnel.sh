#!/usr/bin/env bash
# Opens Grafana (which listens only on the edge machine's localhost) on YOUR laptop through an SSH tunnel.
# Usage: bash scripts/tunnel.sh      then open http://localhost:3000   (Ctrl+C closes the tunnel)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
KEY="${KEY:-$HOME/.ssh/haystack-key.pem}"
EDGE="$(terraform -chdir="$ROOT/infra/terraform" output -raw edge_public_ip)"

echo "Grafana: http://localhost:3000   (dashboard: Haystack > Haystack overview)"
echo "Prometheus: http://localhost:9090"
echo "Press Ctrl+C to close the tunnel."
exec ssh -i "$KEY" -o StrictHostKeyChecking=accept-new -N \
  -L 3000:127.0.0.1:3000 -L 9090:127.0.0.1:9090 "ubuntu@$EDGE"
