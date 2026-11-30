# Haystack File System

A Haystack-style photo store running on three AWS machines. It is Lab 3 of 00304N Distributed Processing (Alexandria National University, College of Computing, Cyber Security Program).

A **directory** (metadata in MongoDB, cached in Redis) and an **object store** (photos on disk, cached in Redis) sit behind one **NGINX** entry point. Each store has its own in-memory cache, as the lab requires. The whole environment is created with Terraform and removed with one command.

![AWS architecture](docs/aws-architecture.png)

## How it works

| Machine | Private IP | Runs | Role |
| --- | --- | --- | --- |
| edge | 10.0.1.30 | NGINX, Prometheus, Grafana, exporters | Only public entry point, rate limit, web UI, monitoring |
| app | 10.0.1.20 | API (Go), MongoDB, Redis (directory cache) | Directory: metadata and request handling |
| data | 10.0.1.10 | Photostore (Go), Redis (photo cache), local disk | Object store: the photo bytes |

Traffic flows `internet -> edge:80 -> app:8080 -> data:8081`. Each hop is allowed only from the machine before it by security groups. SSH is allowed only from the operator's own /32, and port 9100 (node_exporter) only from edge.

**Read:** NGINX forwards to the API. The API checks the directory cache, falls back to MongoDB, then asks the photostore, which checks the photo cache and falls back to disk. Responses carry `X-Dir-Cache` and `X-Photo-Cache` (HIT or MISS).

**Write:** bytes are stored first, then metadata. If the metadata write fails, the API deletes the bytes again. **Delete:** metadata first, then bytes. The order, not a transaction, keeps the two stores consistent: a crash leaves an orphan file at worst, never a dangling entry.

**Failure behaviour:** both caches fail open. A Redis outage costs speed, not availability.

## Tech

Go (standard library only, plus the MongoDB driver in the API), NGINX, Redis, MongoDB 7, Docker Compose, Terraform, GitHub Actions, Prometheus, Grafana, k6.

## Repository layout

```
services/photostore/   Go object store (disk, Redis cache)
services/api/          Go directory API (MongoDB, Redis cache, metrics)
deploy/nginx/          NGINX config template and web UI
deploy/compose/        Docker Compose files (local and one per AWS machine)
deploy/monitoring/     Prometheus config and provisioned Grafana dashboard
infra/terraform/       VPC, subnet, security groups, 3 EC2 instances
scripts/               up, down, deploy, demo, tunnel, smoke tests
loadtest/              seed, k6 read test, analysis, saved results
docs/RUNBOOK.md        Step-by-step run and demo guide
.github/workflows/     CI (8 jobs)
```

## Run it

Needs: AWS CLI with a profile named `haystack`, Terraform, Docker, `make`, and an EC2 key pair named `haystack-key` in `~/.ssh/haystack-key.pem`.

```bash
make up         # create AWS infrastructure, deploy, smoke test (about 12 minutes)
make demo       # upload a photo and trace one request id across all three machines
make loadtest   # cache-on vs cache-off comparison, report in loadtest/results/
make monitor    # SSH tunnel: Grafana at http://localhost:3000
make status     # what is running
make stop       # stop the instances (start again with make start)
make down       # destroy everything and check nothing is left billing
```

Run `make down` when you finish: the three t3.small instances bill while they exist. Full details are in [docs/RUNBOOK.md](docs/RUNBOOK.md).

## API

| Method and path | What it does |
| --- | --- |
| `POST /photos` | Upload an image (type detected from content, others get 415; NGINX rejects bodies over 11 MB) |
| `GET /photos` | List photos |
| `GET /photos/{id}` | Photo bytes |
| `GET /photos/{id}/meta` | Photo metadata |
| `DELETE /photos/{id}` | Delete photo |
| `GET /healthz`, `/readyz`, `/metrics` | Health, readiness, Prometheus metrics |

## Measured results

Same k6 read test, run three times on the AWS deployment.

| Caches | Requests per second | Median latency |
| --- | --- | --- |
| Off | 603 to 617 | 70 to 71 ms |
| Warm | 781 to 799 | 30 to 32 ms |

Grafana showed a peak near 817 requests per second with a 99.9% directory-cache hit ratio. The photos are small and the network is fast, so the benefit shows up under load, not per request. Throughput is bounded by a t3.small, and k6 runs on the edge machine. See `loadtest/results/` for the reports.

## Trade-offs

- Photos live on one disk, with no replication (Haystack replicates; we kept the scope to the brief).
- No NAT gateway and no private subnet: cheaper and simpler, isolation comes from security groups.
- MongoDB has no authentication, protected by the security-group chain only.
- Terraform state is local, not in a remote bucket.

## Team

| Name | ID |
| --- | --- |
| Islam Faysal Fouad | 2305129 |
| Abdelrahman Nashat | 2305161 |
| Kareem Hamed | 2305019 |
