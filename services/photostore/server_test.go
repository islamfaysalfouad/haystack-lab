package main

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T, cache Cache) (*httptest.Server, *Server) {
	t.Helper()
	store, err := NewDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewServer(store, cache, time.Minute, 1024, log)
	ts := httptest.NewServer(s.Routes())
	t.Cleanup(ts.Close)
	return ts, s
}

func do(t *testing.T, method, url string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestPutGetDelete(t *testing.T) {
	ts, _ := newTestServer(t, NoopCache{})
	photo := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")

	if r := do(t, "PUT", ts.URL+"/photos/cat1", photo); r.StatusCode != 201 {
		t.Fatalf("put: %d", r.StatusCode)
	}
	r := do(t, "GET", ts.URL+"/photos/cat1", nil)
	got, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || !bytes.Equal(got, photo) {
		t.Fatalf("get: %d %q", r.StatusCode, got)
	}
	if ct := r.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content-type = %q", ct)
	}
	if r := do(t, "DELETE", ts.URL+"/photos/cat1", nil); r.StatusCode != 204 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if r := do(t, "GET", ts.URL+"/photos/cat1", nil); r.StatusCode != 404 {
		t.Fatalf("get after delete: %d", r.StatusCode)
	}
}

func TestValidation(t *testing.T) {
	ts, _ := newTestServer(t, NoopCache{})
	if r := do(t, "GET", ts.URL+"/photos/bad.id", nil); r.StatusCode != 400 {
		t.Fatalf("bad id: %d", r.StatusCode)
	}
	if r := do(t, "PUT", ts.URL+"/photos/x", nil); r.StatusCode != 400 {
		t.Fatalf("empty body: %d", r.StatusCode)
	}
	if r := do(t, "PUT", ts.URL+"/photos/x", bytes.Repeat([]byte("a"), 2000)); r.StatusCode != 413 {
		t.Fatalf("too large: %d", r.StatusCode)
	}
	if r := do(t, "GET", ts.URL+"/photos/nope", nil); r.StatusCode != 404 {
		t.Fatalf("missing: %d", r.StatusCode)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	store, _ := NewDiskStore(t.TempDir())
	for _, id := range []string{"../etc/passwd", "a/b", "", strings.Repeat("a", 65)} {
		if err := store.Put(id, []byte("x")); err != ErrInvalidID {
			t.Errorf("id %q: expected ErrInvalidID, got %v", id, err)
		}
	}
}

// Needs the redis-server binary; skipped if it is not installed.
func TestRedisCacheHitMiss(t *testing.T) {
	bin, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server not installed")
	}
	addr := "127.0.0.1:36379"
	cmd := exec.Command(bin, "--port", "36379", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })

	var rc *RedisCache
	for i := 0; i < 50; i++ {
		if rc, err = NewRedisCache(addr, 4); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	ts, s := newTestServer(t, rc)
	do(t, "PUT", ts.URL+"/photos/p1", []byte("hello-photo"))

	if x := do(t, "GET", ts.URL+"/photos/p1", nil).Header.Get("X-Cache"); x != "MISS" {
		t.Fatalf("first read X-Cache = %q, want MISS", x)
	}
	if x := do(t, "GET", ts.URL+"/photos/p1", nil).Header.Get("X-Cache"); x != "HIT" {
		t.Fatalf("second read X-Cache = %q, want HIT", x)
	}
	// Overwrite must invalidate the cached copy.
	do(t, "PUT", ts.URL+"/photos/p1", []byte("new-bytes"))
	r := do(t, "GET", ts.URL+"/photos/p1", nil)
	got, _ := io.ReadAll(r.Body)
	if string(got) != "new-bytes" || r.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("stale cache: %q %s", got, r.Header.Get("X-Cache"))
	}
	if s.hits.Load() != 1 || s.misses.Load() != 2 {
		t.Fatalf("counters hits=%d misses=%d", s.hits.Load(), s.misses.Load())
	}
}

func TestCacheDownFallsBackToDisk(t *testing.T) {
	// Redis address nobody listens on: requests must still succeed from disk.
	rc := &RedisCache{addr: "127.0.0.1:1", pool: make(chan net.Conn, 1), dial: 100 * time.Millisecond, rwTTL: 100 * time.Millisecond}
	ts, _ := newTestServer(t, rc)
	do(t, "PUT", ts.URL+"/photos/p2", []byte("still-works"))
	r := do(t, "GET", ts.URL+"/photos/p2", nil)
	got, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || string(got) != "still-works" {
		t.Fatalf("fallback failed: %d %q", r.StatusCode, got)
	}
}
