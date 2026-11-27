package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- fakes ----------------------------------------------------------------

type memDir struct {
	mu      sync.Mutex
	m       map[string]Meta
	failPut bool
	gets    int
}

func newMemDir() *memDir { return &memDir{m: map[string]Meta{}} }

func (d *memDir) Put(_ context.Context, m Meta) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failPut {
		return errors.New("mongo down")
	}
	d.m[m.ID] = m
	return nil
}
func (d *memDir) Get(_ context.Context, id string) (Meta, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gets++
	m, ok := d.m[id]
	if !ok {
		return Meta{}, ErrNotFound
	}
	return m, nil
}
func (d *memDir) Delete(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.m[id]; !ok {
		return ErrNotFound
	}
	delete(d.m, id)
	return nil
}
func (d *memDir) List(_ context.Context, limit int) ([]Meta, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []Meta{}
	for _, m := range d.m {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (d *memDir) Ping(context.Context) error  { return nil }
func (d *memDir) Close(context.Context) error { return nil }

// fakeStore imitates the photostore service (PUT/GET/DELETE /photos/{id}).
type fakeStore struct {
	mu   sync.Mutex
	data map[string][]byte
	seen map[string]bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{data: map[string][]byte{}, seen: map[string]bool{}}
}
func (f *fakeStore) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.data) }
func (f *fakeStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/healthz" {
		w.Write([]byte("ok"))
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/photos/")
	switch r.Method {
	case "PUT":
		b, _ := io.ReadAll(r.Body)
		f.data[id] = b
		delete(f.seen, id)
		w.WriteHeader(201)
	case "GET":
		b, ok := f.data[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if f.seen[id] {
			w.Header().Set("X-Cache", "HIT")
		} else {
			w.Header().Set("X-Cache", "MISS")
			f.seen[id] = true
		}
		w.Write(b)
	case "DELETE":
		delete(f.data, id)
		w.WriteHeader(204)
	}
}

// ---- harness --------------------------------------------------------------

type env struct {
	api   *httptest.Server
	store *httptest.Server
	fs    *fakeStore
	dir   *memDir
	srv   *Server
}

var png = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 64)...)

func newEnv(t *testing.T, cache Cache) *env {
	t.Helper()
	fs := newFakeStore()
	st := httptest.NewServer(fs)
	t.Cleanup(st.Close)
	d := newMemDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(d, cache, Config{PhotoStoreURL: st.URL, CacheTTL: time.Minute, MaxBytes: 1024}, log)
	api := httptest.NewServer(srv.Routes())
	t.Cleanup(api.Close)
	return &env{api, st, fs, d, srv}
}

func do(t *testing.T, method, url, ctype string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func upload(t *testing.T, e *env, data []byte) PublicMeta {
	t.Helper()
	r := do(t, "POST", e.api.URL+"/photos?name=cat.png", "application/octet-stream", data)
	if r.StatusCode != 201 {
		t.Fatalf("upload status %d", r.StatusCode)
	}
	var pm PublicMeta
	if err := json.NewDecoder(r.Body).Decode(&pm); err != nil {
		t.Fatal(err)
	}
	return pm
}

// ---- tests ----------------------------------------------------------------

func TestFullLifecycle(t *testing.T) {
	e := newEnv(t, NoopCache{})
	pm := upload(t, e, png)
	if pm.ContentType != "image/png" || pm.Size != int64(len(png)) || pm.Name != "cat.png" || pm.URL != "/photos/"+pm.ID {
		t.Fatalf("bad meta: %+v", pm)
	}
	if strings.Contains(mustBody(t, do(t, "GET", e.api.URL+"/photos/"+pm.ID+"/meta", "", nil)), e.store.URL) {
		t.Fatal("meta endpoint leaks internal store address")
	}
	r := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil)
	if r.StatusCode != 200 || !bytes.Equal([]byte(mustBody(t, r)), png) || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("get failed: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	var list []PublicMeta
	json.Unmarshal([]byte(mustBody(t, do(t, "GET", e.api.URL+"/photos", "", nil))), &list)
	if len(list) != 1 || list[0].ID != pm.ID {
		t.Fatalf("list: %+v", list)
	}
	if r := do(t, "DELETE", e.api.URL+"/photos/"+pm.ID, "", nil); r.StatusCode != 204 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if r := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil); r.StatusCode != 404 {
		t.Fatalf("get after delete: %d", r.StatusCode)
	}
	if e.fs.count() != 0 {
		t.Fatal("bytes not removed from photostore")
	}
}

func mustBody(t *testing.T, r *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestValidation(t *testing.T) {
	e := newEnv(t, NoopCache{})
	cases := []struct {
		name, method, path, ctype string
		body                      []byte
		want                      int
	}{
		{"not an image", "POST", "/photos", "image/png", []byte("hello, I am text"), 415},
		{"empty", "POST", "/photos", "", nil, 400},
		{"too large", "POST", "/photos", "", append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 3000)...), 413},
		{"bad id", "GET", "/photos/bad.id", "", nil, 400},
		{"unknown id", "GET", "/photos/nope", "", nil, 404},
		{"delete unknown", "DELETE", "/photos/nope", "", nil, 404},
	}
	for _, c := range cases {
		if r := do(t, c.method, e.api.URL+c.path, c.ctype, c.body); r.StatusCode != c.want {
			t.Errorf("%s: got %d want %d", c.name, r.StatusCode, c.want)
		}
	}
}

func TestMultipartUpload(t *testing.T) {
	e := newEnv(t, NoopCache{})
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", `C:\Users\x\..\holiday.png`)
	fw.Write(png)
	mw.Close()
	r := do(t, "POST", e.api.URL+"/photos", mw.FormDataContentType(), buf.Bytes())
	var pm PublicMeta
	json.Unmarshal([]byte(mustBody(t, r)), &pm)
	if r.StatusCode != 201 || pm.Name != "holiday.png" {
		t.Fatalf("multipart: %d name=%q", r.StatusCode, pm.Name)
	}
}

func TestDirectoryDownLeavesNoOrphan(t *testing.T) {
	e := newEnv(t, NoopCache{})
	e.dir.failPut = true
	if r := do(t, "POST", e.api.URL+"/photos", "", png); r.StatusCode != 503 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if e.fs.count() != 0 {
		t.Fatal("orphan photo left in store after directory failure")
	}
}

func TestPhotoStoreDown(t *testing.T) {
	e := newEnv(t, NoopCache{})
	pm := upload(t, e, png)
	e.store.Close()
	if r := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil); r.StatusCode != 502 {
		t.Fatalf("get: %d", r.StatusCode)
	}
	if r := do(t, "POST", e.api.URL+"/photos", "", png); r.StatusCode != 502 {
		t.Fatalf("upload: %d", r.StatusCode)
	}
	if len(e.dir.m) != 1 {
		t.Fatal("metadata written although photo bytes were not stored")
	}
	if r := do(t, "GET", e.api.URL+"/readyz", "", nil); r.StatusCode != 503 {
		t.Fatalf("readyz: %d", r.StatusCode)
	}
}

func TestCacheDownFailsOpen(t *testing.T) {
	dead := &RedisCache{addr: "127.0.0.1:1", pool: make(chan net.Conn, 1), dial: 100 * time.Millisecond, rwTTL: 100 * time.Millisecond}
	e := newEnv(t, dead)
	pm := upload(t, e, png)
	if r := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil); r.StatusCode != 200 {
		t.Fatalf("get with dead cache: %d", r.StatusCode)
	}
}

// Needs the redis-server binary; skipped if it is not installed.
func TestDirectoryCacheHitMiss(t *testing.T) {
	bin, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server not installed")
	}
	cmd := exec.Command(bin, "--port", "36381", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	var rc *RedisCache
	for i := 0; i < 50; i++ {
		if rc, err = NewRedisCache("127.0.0.1:36381", 4); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	e := newEnv(t, rc)
	pm := upload(t, e, png) // upload warms the directory cache
	r1 := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil)
	r2 := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil)
	if r1.Header.Get("X-Dir-Cache") != "HIT" || r2.Header.Get("X-Dir-Cache") != "HIT" {
		t.Fatalf("dir cache: %q %q", r1.Header.Get("X-Dir-Cache"), r2.Header.Get("X-Dir-Cache"))
	}
	if r1.Header.Get("X-Photo-Cache") != "MISS" || r2.Header.Get("X-Photo-Cache") != "HIT" {
		t.Fatalf("photo cache headers: %q %q", r1.Header.Get("X-Photo-Cache"), r2.Header.Get("X-Photo-Cache"))
	}
	if e.dir.gets != 0 {
		t.Fatalf("directory (mongo) was queried %d times despite warm cache", e.dir.gets)
	}
	// Delete must invalidate the cached metadata.
	do(t, "DELETE", e.api.URL+"/photos/"+pm.ID, "", nil)
	if r := do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil); r.StatusCode != 404 {
		t.Fatalf("stale metadata served after delete: %d", r.StatusCode)
	}
}
