#!/usr/bin/env bash
# One command to build everything from nothing: infrastructure -> wait for Docker -> deploy -> smoke test.
# Usage: bash scripts/up.sh      (or: make up)
set -euo pipefail

export AWS_PROFILE="${AWS_PROFILE:-haystack}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TF="$ROOT/infra/terraform"
KEY="${KEY:-$HOME/.ssh/haystack-key.pem}"
SSH_OPTS="-i $KEY -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10"

# SSH is allowed only from this machine's current public IP, so detect it every time.
MY_IP="$(curl -fsS https://checkip.amazonaws.com | tr -d '[:space:]')"
export TF_VAR_my_ip_cidr="${MY_IP}/32"
echo "==> your public IP: $MY_IP"

echo "==> 1/4 terraform apply"
terraform -chdir="$TF" init -input=false >/dev/null
terraform -chdir="$TF" apply -auto-approve -input=false

echo "==> 2/4 waiting for each machine to finish installing Docker (cloud-init)"
for role in edge app data; do
  ip="$(terraform -chdir="$TF" output -raw "${role}_public_ip")"
  for i in $(seq 1 30); do
    # shellcheck disable=SC2086
    if ssh $SSH_OPTS "ubuntu@$ip" 'cloud-init status --wait >/dev/null 2>&1 && docker --version >/dev/null 2>&1'; then
      echo "    $role ($ip) ready"; break
    fi
    [ "$i" -lt 30 ] || { echo "    $role ($ip) did not become ready in time"; exit 1; }
    sleep 10
  done
done

echo "==> 3/4 deploy + 4/4 smoke test"
bash "$ROOT/scripts/deploy.sh"

echo
echo "Done. Site: $(terraform -chdir="$TF" output -raw url)"
