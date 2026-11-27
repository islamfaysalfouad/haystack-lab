#!/usr/bin/env bash
# Destroys every cloud resource Terraform created, then proves nothing is left (nothing left = nothing billed).
# Usage: bash scripts/down.sh      (or: make down)
set -euo pipefail

export AWS_PROFILE="${AWS_PROFILE:-haystack}"
export AWS_REGION="${AWS_REGION:-eu-central-1}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TF="$ROOT/infra/terraform"

# my_ip_cidr is a required variable; destroy does not use it, so any valid value works.
export TF_VAR_my_ip_cidr="${TF_VAR_my_ip_cidr:-0.0.0.0/32}"

echo "==> terraform destroy"
terraform -chdir="$TF" destroy -auto-approve -input=false

echo "==> leftovers check (every section below must be empty)"
q() { aws ec2 "$@" --output text; }
echo "-- running/stopped instances"; q describe-instances --query 'Reservations[].Instances[?State.Name!=`terminated`].[InstanceId,State.Name]'
echo "-- volumes";                   q describe-volumes --query 'Volumes[].VolumeId'
echo "-- elastic IPs";               q describe-addresses --query 'Addresses[].PublicIp'
echo "-- haystack security groups";  q describe-security-groups --query 'SecurityGroups[?starts_with(GroupName,`haystack`)].GroupName'
echo "-- non-default VPCs";          q describe-vpcs --query 'Vpcs[?IsDefault==`false`].VpcId'
