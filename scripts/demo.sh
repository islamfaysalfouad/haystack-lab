#!/usr/bin/env bash
# Demo helper: prints the site URL, runs the smoke test, then shows the SAME photo request
# in the log of each of the three machines (proof the request crossed all of them).
set -euo pipefail

export AWS_PROFILE="${AWS_PROFILE:-haystack}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TF="$ROOT/infra/terraform"
KEY="${KEY:-$HOME/.ssh/haystack-key.pem}"
SSH_OPTS="-i $KEY -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10"

EDGE="$(terraform -chdir="$TF" output -raw edge_public_ip)"
APP="$(terraform -chdir="$TF" output -raw app_public_ip)"
DATA="$(terraform -chdir="$TF" output -raw data_public_ip)"

echo "Site: http://$EDGE/"
bash "$ROOT/scripts/smoke-edge.sh" "http://$EDGE" || true

echo
echo "Now open the site, upload and reload a photo, then press Enter to show the logs."
read -r _

# shellcheck disable=SC2086
{
echo "--- EDGE (nginx)";      ssh $SSH_OPTS "ubuntu@$EDGE" 'cd ~/haystack && docker compose -f deploy/compose/aws-edge.yml logs --no-log-prefix --tail 300 nginx | grep "/photos" | tail -3'
echo "--- APP (api)";         ssh $SSH_OPTS "ubuntu@$APP"  'cd ~/haystack && docker compose -f deploy/compose/aws-app.yml logs --no-log-prefix --tail 300 api | grep -v healthz | tail -3'
echo "--- DATA (photostore)"; ssh $SSH_OPTS "ubuntu@$DATA" 'cd ~/haystack && docker compose -f deploy/compose/aws-data.yml logs --no-log-prefix --tail 300 photostore | grep -v healthz | tail -3'
}
