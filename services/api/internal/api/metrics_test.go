package api

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// memCache is an in-process Cache so these tests do not need a redis-server.
type memCache struct {
	mu sync.Mutex
	m  map[string][]byte
}

func newMemCache() *memCache { return &memCache{m: map[string][]byte{}} }
func (c *memCache) Get(k string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok, nil
}
func (c *memCache) Set(k string, v []byte, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = v
	return nil
}
func (c *memCache) Delete(k string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, k)
	return nil
}
func (c *memCache) Close() error { return nil }

func scrape(t *testing.T, e *env) string {
	t.Helper()
	r := do(t, "GET", e.api.URL+"/metrics", "", nil)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	return mustBody(t, r)
}

// value returns the number on the first line starting with prefix.
func value(t *testing.T, text, prefix string) float64 {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, prefix)), 64)
			if err != nil {
				t.Fatalf("bad line %q: %v", line, err)
			}
			return f
		}
	}
	t.Fatalf("no line starting with %q in:\n%s", prefix, text)
	return 0
}

func TestMetricsCountReadsByCacheState(t *testing.T) {
	e := newEnv(t, newMemCache())
	pm := upload(t, e, png)
	for i := 0; i < 3; i++ { // 1st read: dir HIT (write-through on upload), photo MISS; then photo HIT
		do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil)
	}
	do(t, "GET", e.api.URL+"/photos/doesnotexist", "", nil) // 404

	out := scrape(t, e)
	if v := value(t, out, `haystack_photo_read_duration_seconds_count{dir_cache="HIT",photo_cache="MISS"} `); v != 1 {
		t.Fatalf("HIT/MISS count = %v", v)
	}
	if v := value(t, out, `haystack_photo_read_duration_seconds_count{dir_cache="HIT",photo_cache="HIT"} `); v != 2 {
		t.Fatalf("HIT/HIT count = %v", v)
	}
	if v := value(t, out, `haystack_http_requests_total{route="GET /photos/{id}",code="200"} `); v != 3 {
		t.Fatalf("200 reads = %v", v)
	}
	if v := value(t, out, `haystack_http_requests_total{route="GET /photos/{id}",code="404"} `); v != 1 {
		t.Fatalf("404 reads = %v", v)
	}
	if v := value(t, out, `haystack_http_requests_total{route="POST /photos",code="201"} `); v != 1 {
		t.Fatalf("uploads = %v", v)
	}
	if v := value(t, out, "haystack_uploads_total "); v != 1 {
		t.Fatalf("uploads_total = %v", v)
	}
	// the scrape itself must not be counted as API traffic
	if strings.Contains(out, `route="GET /metrics"`) {
		t.Fatal("/metrics counted itself")
	}
}

// Histogram buckets must be cumulative and end with +Inf == count (Prometheus relies on this).
func TestMetricsHistogramIsCumulative(t *testing.T) {
	e := newEnv(t, NoopCache{})
	pm := upload(t, e, png)
	for i := 0; i < 5; i++ {
		do(t, "GET", e.api.URL+"/photos/"+pm.ID, "", nil)
	}
	out := scrape(t, e)
	var prev float64 = -1
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, `haystack_photo_read_duration_seconds_bucket{dir_cache="MISS",photo_cache="MISS"`) {
			continue
		}
		f, _ := strconv.ParseFloat(line[strings.LastIndex(line, " ")+1:], 64)
		if f < prev {
			t.Fatalf("buckets not cumulative: %s", line)
		}
		prev = f
		n++
	}
	if n != len(latencyBuckets)+1 {
		t.Fatalf("want %d bucket lines, got %d", len(latencyBuckets)+1, n)
	}
	count := value(t, out, `haystack_photo_read_duration_seconds_count{dir_cache="MISS",photo_cache="MISS"} `)
	if prev != count {
		t.Fatalf("+Inf bucket %v != count %v", prev, count)
	}
}

func TestRouteLabelHasBoundedCardinality(t *testing.T) {
	e := newEnv(t, NoopCache{})
	for _, id := range []string{"a", "b", "c", "d"} {
		do(t, "GET", e.api.URL+"/photos/"+id, "", nil)
	}
	do(t, "GET", e.api.URL+"/some/random/path", "", nil)
	out := scrape(t, e)
	if strings.Count(out, `haystack_http_requests_total{route="GET /photos/{id}",code="404"}`) != 1 {
		t.Fatalf("per-id series leaked:\n%s", out)
	}
	if !strings.Contains(out, `route="unmatched"`) {
		t.Fatal("unmatched route missing")
	}
}
