#!/usr/bin/env bash
# Stop or start the three machines. A stopped machine costs almost nothing (you still pay for its small disk).
# Usage: bash scripts/aws-power.sh stop|start|status
set -euo pipefail
export AWS_PROFILE="${AWS_PROFILE:-haystack}"

ids_in_state() {
  aws ec2 describe-instances \
    --filters "Name=tag:Name,Values=haystack-*" "Name=instance-state-name,Values=$1" \
    --query 'Reservations[].Instances[].InstanceId' --output text
}

case "${1:-}" in
  stop)
    ids="$(ids_in_state running)"
    [ -n "$ids" ] || { echo "nothing is running"; exit 0; }
    # shellcheck disable=SC2086
    aws ec2 stop-instances --instance-ids $ids >/dev/null
    echo "stopping: $ids"
    ;;
  start)
    ids="$(ids_in_state stopped)"
    [ -n "$ids" ] || { echo "nothing is stopped"; exit 0; }
    # shellcheck disable=SC2086
    aws ec2 start-instances --instance-ids $ids >/dev/null
    # shellcheck disable=SC2086
    aws ec2 wait instance-running --instance-ids $ids
    echo "running again. New public IPs:"
    ;&
  status)
    aws ec2 describe-instances --filters "Name=tag:Name,Values=haystack-*" \
      --query 'Reservations[].Instances[].[Tags[?Key==`Name`]|[0].Value,State.Name,PublicIpAddress,PrivateIpAddress]' --output table
    ;;
  *) echo "usage: $0 stop|start|status"; exit 1 ;;
esac
