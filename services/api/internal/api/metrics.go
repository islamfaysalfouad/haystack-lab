package api

import (
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// A tiny, dependency-free Prometheus exporter (text exposition format 0.0.4).
// We only need counters and histograms, so this avoids pulling in a client library.

// Latency buckets in seconds: from 1 ms (cache hit) to 5 s (something is badly wrong).
var latencyBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type histogram struct {
	counts []uint64 // one per bucket (not cumulative; made cumulative when rendered)
	sum    float64
	n      uint64
}

func (h *histogram) observe(sec float64) {
	if h.counts == nil {
		h.counts = make([]uint64, len(latencyBuckets))
	}
	for i, le := range latencyBuckets {
		if sec <= le {
			h.counts[i]++
			break
		}
	}
	h.sum += sec
	h.n++
}

type metrics struct {
	mu       sync.Mutex
	requests map[string]uint64     // key: route \x00 code
	reqDur   map[string]*histogram // key: route
	reads    map[string]*histogram // key: dirCache \x00 photoCache  (successful photo reads only)
}

func newMetrics() *metrics {
	return &metrics{requests: map[string]uint64{}, reqDur: map[string]*histogram{}, reads: map[string]*histogram{}}
}

func (m *metrics) observeRequest(route string, code int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[fmt.Sprintf("%s\x00%d", route, code)]++
	h := m.reqDur[route]
	if h == nil {
		h = &histogram{}
		m.reqDur[route] = h
	}
	h.observe(d.Seconds())
}

// observeRead records one successful photo download, labelled by which cache layers answered.
func (m *metrics) observeRead(dirCache, photoCache string, d time.Duration) {
	if dirCache == "" {
		dirCache = "none"
	}
	if photoCache == "" {
		photoCache = "none"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := dirCache + "\x00" + photoCache
	h := m.reads[k]
	if h == nil {
		h = &histogram{}
		m.reads[k] = h
	}
	h.observe(d.Seconds())
}

func sortedKeys[V any](mp map[string]V) []string {
	keys := make([]string, 0, len(mp))
	for k := range mp {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeHistogram(sb *strings.Builder, name, labels string, h *histogram) {
	sep := ""
	if labels != "" {
		sep = ","
	}
	var cum uint64
	for i, le := range latencyBuckets {
		if h.counts != nil {
			cum += h.counts[i]
		}
		fmt.Fprintf(sb, "%s_bucket{%s%sle=\"%g\"} %d\n", name, labels, sep, le, cum)
	}
	fmt.Fprintf(sb, "%s_bucket{%s%sle=\"+Inf\"} %d\n", name, labels, sep, h.n)
	fmt.Fprintf(sb, "%s_sum{%s} %g\n", name, labels, h.sum)
	fmt.Fprintf(sb, "%s_count{%s} %d\n", name, labels, h.n)
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	var sb strings.Builder
	m := s.metrics
	m.mu.Lock()

	sb.WriteString("# HELP haystack_http_requests_total HTTP requests handled by the API.\n# TYPE haystack_http_requests_total counter\n")
	for _, k := range sortedKeys(m.requests) {
		route, code, _ := strings.Cut(k, "\x00")
		fmt.Fprintf(&sb, "haystack_http_requests_total{route=%q,code=%q} %d\n", route, code, m.requests[k])
	}

	sb.WriteString("# HELP haystack_http_request_duration_seconds API request latency by route.\n# TYPE haystack_http_request_duration_seconds histogram\n")
	for _, route := range sortedKeys(m.reqDur) {
		writeHistogram(&sb, "haystack_http_request_duration_seconds", fmt.Sprintf("route=%q", route), m.reqDur[route])
	}

	sb.WriteString("# HELP haystack_photo_read_duration_seconds Successful photo reads, by which cache layers answered (HIT/MISS).\n# TYPE haystack_photo_read_duration_seconds histogram\n")
	for _, k := range sortedKeys(m.reads) {
		d, p, _ := strings.Cut(k, "\x00")
		writeHistogram(&sb, "haystack_photo_read_duration_seconds", fmt.Sprintf("dir_cache=%q,photo_cache=%q", d, p), m.reads[k])
	}
	m.mu.Unlock()

	counter := func(name, help string, v int64) {
		fmt.Fprintf(&sb, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", name, help, name, name, v)
	}
	counter("haystack_uploads_total", "Photos uploaded.", s.uploads.Load())
	counter("haystack_downloads_total", "Photos downloaded.", s.downloads.Load())
	counter("haystack_deletes_total", "Photos deleted.", s.deletes.Load())
	counter("haystack_dir_cache_hits_total", "Metadata lookups answered by the directory cache.", s.dirHits.Load())
	counter("haystack_dir_cache_misses_total", "Metadata lookups that went to MongoDB.", s.dirMisses.Load())

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(&sb, "# HELP haystack_go_goroutines Goroutines in the API process.\n# TYPE haystack_go_goroutines gauge\nhaystack_go_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(&sb, "# HELP haystack_go_heap_alloc_bytes Heap memory in use.\n# TYPE haystack_go_heap_alloc_bytes gauge\nhaystack_go_heap_alloc_bytes %d\n", ms.HeapAlloc)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Write([]byte(sb.String()))
}

// statusRecorder remembers the status code so the middleware can count it.
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// routeLabel turns a request into a low-cardinality label such as "GET /photos/{id}".
// (Using the raw path would create one time series per photo id.)
func routeLabel(r *http.Request) string {
	method := r.Method
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead:
	default:
		method = "OTHER"
	}
	p := r.URL.Path
	switch {
	case p == "/photos", p == "/healthz", p == "/readyz", p == "/stats", p == "/metrics":
		return method + " " + p
	case strings.HasPrefix(p, "/photos/") && strings.HasSuffix(p, "/meta"):
		return method + " /photos/{id}/meta"
	case strings.HasPrefix(p, "/photos/"):
		return method + " /photos/{id}"
	}
	return "unmatched"
}
