package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Config struct {
	PhotoStoreURL string        // e.g. http://10.0.3.10:8081 (no trailing slash)
	CacheTTL      time.Duration // directory-cache lifetime
	MaxBytes      int64         // max photo size
}

type Server struct {
	dir    Directory
	cache  Cache
	client *http.Client
	cfg    Config
	log    *slog.Logger

	metrics *metrics

	uploads, downloads, deletes, dirHits, dirMisses atomic.Int64
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func New(dir Directory, cache Cache, cfg Config, log *slog.Logger) *Server {
	cfg.PhotoStoreURL = strings.TrimRight(cfg.PhotoStoreURL, "/")
	return &Server{dir: dir, cache: cache, cfg: cfg, log: log, metrics: newMetrics(),
		client: &http.Client{Timeout: 15 * time.Second}}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /photos", s.handleUpload)
	mux.HandleFunc("GET /photos", s.handleList)
	mux.HandleFunc("GET /photos/{id}", s.handleGet)
	mux.HandleFunc("GET /photos/{id}/meta", s.handleMeta)
	mux.HandleFunc("DELETE /photos/{id}", s.handleDelete)
	// liveness: "the process is up". readiness: "its dependencies work too".
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.HandleFunc("GET /metrics", s.handleMetrics) // for Prometheus; NGINX does not forward it to the internet
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "uploads %d\ndownloads %d\ndeletes %d\ndir_cache_hits %d\ndir_cache_misses %d\n",
			s.uploads.Load(), s.downloads.Load(), s.deletes.Load(), s.dirHits.Load(), s.dirMisses.Load())
	})
	return s.logging(mux)
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		dur := time.Since(start)
		route := routeLabel(r)
		code := rec.code
		if code == 0 {
			code = http.StatusOK
		}
		if route != "GET /metrics" {
			s.metrics.observeRequest(route, code, dur)
		}
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "dur", dur.String())
	})
}

func metaKey(id string) string { return "meta:" + id }

func newID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Server) storeReq(ctx context.Context, method, base, id string, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/photos/"+id, rd)
	if err != nil {
		return nil, err
	}
	return s.client.Do(req)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// readUpload accepts either a raw image body (curl --data-binary) or a
// multipart form with a "file" field (browser forms).
func (s *Server) readUpload(w http.ResponseWriter, r *http.Request) (data []byte, name string, status int, msg string) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBytes+(1<<20)) // +1MB for multipart framing
	var err error
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "multipart/form-data" {
		f, hdr, ferr := r.FormFile("file")
		if ferr == nil {
			defer f.Close()
			name = hdr.Filename
			data, err = io.ReadAll(f)
		} else {
			err = ferr
		}
	} else {
		name = r.URL.Query().Get("name")
		data, err = io.ReadAll(r.Body)
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, "", http.StatusRequestEntityTooLarge, "photo too large"
		}
		return nil, "", http.StatusBadRequest, "cannot read upload"
	}
	if len(data) == 0 {
		return nil, "", http.StatusBadRequest, "empty body"
	}
	if int64(len(data)) > s.cfg.MaxBytes {
		return nil, "", http.StatusRequestEntityTooLarge, "photo too large"
	}
	return data, name, 0, ""
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	data, name, status, msg := s.readUpload(w, r)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	ctype := http.DetectContentType(data) // sniff real bytes, never trust the client header
	if !strings.HasPrefix(ctype, "image/") {
		http.Error(w, "only images are accepted", http.StatusUnsupportedMediaType)
		return
	}
	id := newID()
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "/" || name == "" {
		name = id
	}
	if len(name) > 100 {
		name = name[:100]
	}
	sum := sha256.Sum256(data)
	meta := Meta{ID: id, Name: name, ContentType: ctype, Size: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]), Store: s.cfg.PhotoStoreURL, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	ctx := r.Context()

	// ORDER MATTERS: bytes first, metadata second. A photo that exists without
	// metadata is harmless garbage; metadata pointing to a missing photo would
	// be a visible bug.
	resp, err := s.storeReq(ctx, http.MethodPut, meta.Store, id, data)
	if err != nil {
		s.log.Error("photostore put", "id", id, "err", err)
		http.Error(w, "photo store unavailable", http.StatusBadGateway)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		s.log.Error("photostore put status", "id", id, "status", resp.StatusCode)
		http.Error(w, "photo store error", http.StatusBadGateway)
		return
	}
	if err := s.dir.Put(ctx, meta); err != nil {
		s.log.Error("directory put", "id", id, "err", err)
		// Compensate: remove the orphan bytes (best effort).
		if r2, e := s.storeReq(context.WithoutCancel(ctx), http.MethodDelete, meta.Store, id, nil); e == nil {
			r2.Body.Close()
		}
		http.Error(w, "directory unavailable", http.StatusServiceUnavailable)
		return
	}
	if b, err := json.Marshal(meta); err == nil {
		if err := s.cache.Set(metaKey(id), b, s.cfg.CacheTTL); err != nil {
			s.log.Warn("cache set failed", "id", id, "err", err)
		}
	}
	s.uploads.Add(1)
	w.Header().Set("Location", "/photos/"+id)
	writeJSON(w, http.StatusCreated, meta.Public())
}

// lookup finds metadata: directory cache first, MongoDB second.
// A cache error is never fatal (fail-open); a directory error is.
func (s *Server) lookup(ctx context.Context, id string) (Meta, string, error) {
	if b, ok, err := s.cache.Get(metaKey(id)); err != nil {
		s.log.Warn("dir cache get failed (falling back to directory)", "id", id, "err", err)
	} else if ok {
		var m Meta
		if json.Unmarshal(b, &m) == nil {
			s.dirHits.Add(1)
			return m, "HIT", nil
		}
	}
	m, err := s.dir.Get(ctx, id)
	if err != nil {
		return Meta{}, "", err
	}
	s.dirMisses.Add(1)
	if b, err := json.Marshal(m); err == nil {
		if err := s.cache.Set(metaKey(id), b, s.cfg.CacheTTL); err != nil {
			s.log.Warn("cache set failed", "id", id, "err", err)
		}
	}
	return m, "MISS", nil
}

func (s *Server) lookupOrFail(w http.ResponseWriter, r *http.Request) (Meta, string, bool) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return Meta{}, "", false
	}
	m, st, err := s.lookup(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return Meta{}, "", false
	}
	if err != nil {
		s.log.Error("directory get", "id", id, "err", err)
		http.Error(w, "directory unavailable", http.StatusServiceUnavailable)
		return Meta{}, "", false
	}
	return m, st, true
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	m, dirStatus, ok := s.lookupOrFail(w, r)
	if !ok {
		return
	}
	resp, err := s.storeReq(r.Context(), http.MethodGet, m.Store, m.ID, nil)
	if err != nil {
		s.log.Error("photostore get", "id", m.ID, "err", err)
		http.Error(w, "photo store unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Metadata exists but the bytes are gone: an inconsistency worth a loud log.
		s.log.Error("photostore get status", "id", m.ID, "status", resp.StatusCode)
		http.Error(w, "photo unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", m.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(m.Size, 10))
	w.Header().Set("X-Dir-Cache", dirStatus)
	photoStatus := resp.Header.Get("X-Cache")
	w.Header().Set("X-Photo-Cache", photoStatus)
	io.Copy(w, resp.Body)
	s.downloads.Add(1)
	s.metrics.observeRead(dirStatus, photoStatus, time.Since(start))
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	m, dirStatus, ok := s.lookupOrFail(w, r)
	if !ok {
		return
	}
	w.Header().Set("X-Dir-Cache", dirStatus)
	writeJSON(w, http.StatusOK, m.Public())
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 100)
	}
	items, err := s.dir.List(r.Context(), limit)
	if err != nil {
		s.log.Error("directory list", "err", err)
		http.Error(w, "directory unavailable", http.StatusServiceUnavailable)
		return
	}
	out := make([]PublicMeta, 0, len(items))
	for _, m := range items {
		out = append(out, m.Public())
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	// Need the Store address: take it from the directory (not the cache).
	m, err := s.dir.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "directory unavailable", http.StatusServiceUnavailable)
		return
	}
	// ORDER MATTERS: remove metadata first so the photo becomes unreachable
	// immediately; leftover bytes are only wasted disk, never a dangling reference.
	if err := s.dir.Delete(r.Context(), id); err != nil && !errors.Is(err, ErrNotFound) {
		s.log.Error("directory delete", "id", id, "err", err)
		http.Error(w, "directory unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.cache.Delete(metaKey(id)); err != nil {
		s.log.Warn("cache delete failed", "id", id, "err", err)
	}
	if resp, err := s.storeReq(context.WithoutCancel(r.Context()), http.MethodDelete, m.Store, id, nil); err != nil {
		s.log.Error("orphaned photo: store delete failed", "id", id, "err", err)
	} else {
		resp.Body.Close()
	}
	s.deletes.Add(1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.dir.Ping(ctx); err != nil {
		http.Error(w, "directory down: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.PhotoStoreURL+"/healthz", nil)
	resp, err := s.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		http.Error(w, "photostore down", http.StatusServiceUnavailable)
		return
	}
	resp.Body.Close()
	w.Write([]byte("ready\n"))
}
