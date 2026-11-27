# Runbook: run Haystack on the discussion day

## One-time checks (do the day before)
- `aws sts get-caller-identity` (profile `haystack`) prints the IAM user, not root.
- `ls ~/.ssh/haystack-key.pem` exists; key pair `haystack-key` exists in eu-central-1.
- `terraform version`, `docker --version`, `rsync --version` all work in WSL.

## Start (about 8 minutes)
```bash
cd /mnt/d/Dist-Labs/Lab3
make up
```
Builds the VPC, security groups and 3 EC2 machines, waits for Docker, deploys all services and runs the smoke test. Success ends with `passed=10 failed=0` and prints the site URL.

## Demo script
1. Open the URL. Upload 3 photos: `dir MISS / photo MISS`.
2. Reload: `dir HIT`. Reload again: `dir HIT / photo HIT`.
3. `make demo`: the same request appears in the nginx, api and photostore logs on three different machines.
4. Delete a photo: it disappears (metadata removed first, then bytes).
5. Show isolation: `ssh` to the edge machine and `curl http://10.0.1.10:8081/healthz` fails (security groups).

## If something goes wrong
- Site does not open: `curl -s http://<edge-ip>/readyz`; then `make deploy`.
- SSH/deploy times out: your public IP changed. `make up` again (re-detects it and updates the rule).
- Plan B (no cloud): `docker compose -f deploy/compose/local.yml up -d --build`, open http://localhost:8080.

## Stop paying
```bash
make down      # destroys everything and prints the leftovers check (must be empty)
```
Pause instead of destroy: `make stop` / `make start` (public IPs change).
