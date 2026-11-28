#!/usr/bin/env python3
"""Load-test helper that runs ON the edge machine (stdlib only, no installs).

  seed.py seed  BASE N SIZE_KB   upload N valid PNG photos (random noise ~SIZE_KB each), save ids to ids.json
  seed.py read  BASE ROUNDS      GET every photo ROUNDS times, one after another
  seed.py clean BASE             DELETE every seeded photo

Uploads go through NGINX, which allows 10 writes/second per client, so we pace ourselves.
"""
import json, os, struct, sys, time, urllib.request, zlib

IDS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "ids.json")


def png(size_kb: int) -> bytes:
    """A real PNG (valid signature, IHDR, IDAT, IEND) filled with random pixels, so it
    is incompressible and the file is about size_kb kilobytes."""
    width = 256
    rows = max(1, (size_kb * 1024) // (width * 3 + 1))
    raw = b"".join(b"\x00" + os.urandom(width * 3) for _ in range(rows))  # filter byte 0 + RGB noise

    def chunk(tag: bytes, body: bytes) -> bytes:
        crc = zlib.crc32(tag + body) & 0xFFFFFFFF
        return struct.pack(">I", len(body)) + tag + body + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", width, rows, 8, 2, 0, 0, 0)  # 8-bit RGB
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr)
            + chunk(b"IDAT", zlib.compress(raw, 1)) + chunk(b"IEND", b""))


def call(method, url, data=None):
    req = urllib.request.Request(url, data=data, method=method)
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.status, r.read()


def seed(base, n, size_kb):
    ids = []
    for i in range(n):
        status, body = call("POST", f"{base}/photos?name=load-{i}.png", png(size_kb))
        assert status == 201, f"upload {i} -> {status}"
        ids.append(json.loads(body)["id"])
        time.sleep(0.12)  # stay under the 10 writes/s rate limit
    json.dump(ids, open(IDS, "w"))
    print(f"seeded {len(ids)} photos (~{size_kb} KB each)")


def read(base, rounds):
    ids = json.load(open(IDS))
    for _ in range(rounds):
        for pid in ids:
            status, _ = call("GET", f"{base}/photos/{pid}")
            assert status == 200, f"GET {pid} -> {status}"
    print(f"read {len(ids) * rounds} photos")


def clean(base):
    if not os.path.exists(IDS):
        return
    for pid in json.load(open(IDS)):
        try:
            call("DELETE", f"{base}/photos/{pid}")
        except Exception as e:  # already gone is fine
            print("skip", pid, e)
        time.sleep(0.12)
    os.remove(IDS)
    print("cleaned")


if __name__ == "__main__":
    cmd, base = sys.argv[1], sys.argv[2].rstrip("/")
    if cmd == "seed":
        seed(base, int(sys.argv[3]), int(sys.argv[4]))
    elif cmd == "read":
        read(base, int(sys.argv[3]))
    elif cmd == "clean":
        clean(base)
    else:
        sys.exit(__doc__)
