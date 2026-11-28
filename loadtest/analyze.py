#!/usr/bin/env python3
"""Reads NGINX JSON access-log lines on stdin and prints latency per cache state.

Only successful photo reads are counted (GET /photos/<id> -> 200). `rt` is the time NGINX
spent on the request (server side, so the client's network does not distort it).
Usage: docker logs compose-nginx-1 | python3 analyze.py [label]
"""
import json, re, sys
from collections import defaultdict

PHOTO = re.compile(r"^/photos/[0-9a-f]+$")


def pct(sorted_ms, p):
    """Nearest-rank percentile."""
    if not sorted_ms:
        return float("nan")
    k = max(0, min(len(sorted_ms) - 1, int(round(p / 100 * len(sorted_ms) + 0.5)) - 1))
    return sorted_ms[k]


def first_float(s):
    try:
        return float(str(s).split(",")[0])
    except ValueError:
        return None


def main():
    label = sys.argv[1] if len(sys.argv) > 1 else ""
    groups = defaultdict(list)
    for line in sys.stdin:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            e = json.loads(line)
        except json.JSONDecodeError:
            continue
        uri = e.get("uri", "").split("?")[0]
        if e.get("method") != "GET" or e.get("status") != 200 or not PHOTO.match(uri):
            continue
        groups[(e.get("dir_cache") or "-", e.get("photo_cache") or "-")].append(float(e["rt"]) * 1000)

    if label:
        print(f"\n== {label}")
    print(f"{'dir':<6}{'photo':<7}{'n':>6}{'p50 ms':>10}{'p95 ms':>10}{'p99 ms':>10}{'mean ms':>10}")
    for (d, p), v in sorted(groups.items()):
        v.sort()
        print(f"{d:<6}{p:<7}{len(v):>6}{pct(v, 50):>10.2f}{pct(v, 95):>10.2f}{pct(v, 99):>10.2f}{sum(v) / len(v):>10.2f}")
    if not groups:
        print("(no photo reads found in this log window)")


if __name__ == "__main__":
    main()
