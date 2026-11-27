#!/usr/bin/env bash
# Copies the repo to the three AWS machines, starts each one, then runs the edge smoke test.
# Usage: bash scripts/deploy.sh            (from the repo root, in WSL)
set -euo pipefail

export AWS_PROFILE="${AWS_PROFILE:-haystack}"
KEY="${KEY:-$HOME/.ssh/haystack-key.pem}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SSH_OPTS="-i $KEY -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10"

# Public IPs change whenever the machines are stopped and started, so always ask AWS.
ip_of() {
  aws ec2 describe-instances \
    --filters "Name=tag:Name,Values=haystack-$1" "Name=instance-state-name,Values=running" \
    --query 'Reservations[0].Instances[0].PublicIpAddress' --output text
}

deploy() {
  local role="$1" ip
  ip="$(ip_of "$role")"
  if [ -z "$ip" ] || [ "$ip" = "None" ]; then echo "haystack-$role is not running (try: bash scripts/aws-power.sh start)"; exit 1; fi
  echo "==> $role ($ip)"
  rsync -az --exclude .git --exclude 'data/' -e "ssh $SSH_OPTS" "$ROOT/" "ubuntu@$ip:~/haystack/"
  # shellcheck disable=SC2086
  ssh $SSH_OPTS "ubuntu@$ip" "cd ~/haystack && docker compose -f deploy/compose/aws-$role.yml up -d --build"
}

# Order matters: the store first, then the app that talks to it, then the edge that talks to the app.
for role in data app edge; do deploy "$role"; done

EDGE_IP="$(ip_of edge)"
echo
echo "Deployed. Open  http://$EDGE_IP/  in your browser."
echo "Running the edge smoke test..."
sleep 5
bash "$ROOT/scripts/smoke-edge.sh" "http://$EDGE_IP"
