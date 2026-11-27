package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

type Server struct {
	store    *DiskStore
	cache    Cache
	cacheTTL time.Duration
	maxBytes int64
	log      *slog.Logger

	hits, misses, puts, deletes atomic.Int64
}

func NewServer(store *DiskStore, cache Cache, ttl time.Duration, maxBytes int64, log *slog.Logger) *Server {
	return &Server{store: store, cache: cache, cacheTTL: ttl, maxBytes: maxBytes, log: log}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /photos/{id}", s.handlePut)
	mux.HandleFunc("GET /photos/{id}", s.handleGet)
	mux.HandleFunc("DELETE /photos/{id}", s.handleDelete)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	// Plain-text counters; Phase 6 will turn these into Prometheus metrics.
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "cache_hits %d\ncache_misses %d\nputs %d\ndeletes %d\n",
			s.hits.Load(), s.misses.Load(), s.puts.Load(), s.deletes.Load())
	})
	return s.logging(mux)
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start).String())
	})
}

func cacheKey(id string) string { return "photo:" + id }

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "photo too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read body", http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "empty body", http.StatusBadRequest)
		return
	}
	if err := s.store.Put(id, data); err != nil {
		if errors.Is(err, ErrInvalidID) {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		s.log.Error("store put", "id", id, "err", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	// The photo may have been overwritten: drop any stale cached copy.
	if err := s.cache.Delete(cacheKey(id)); err != nil {
		s.log.Warn("cache delete failed", "id", id, "err", err)
	}
	s.puts.Add(1)
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	// 1) Try the in-memory cache.
	if data, ok, err := s.cache.Get(cacheKey(id)); err != nil {
		s.log.Warn("cache get failed (falling back to disk)", "id", id, "err", err)
	} else if ok {
		s.hits.Add(1)
		s.writePhoto(w, data, "HIT")
		return
	}

	// 2) Cache miss: read from disk.
	data, err := s.store.Get(id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.log.Error("store get", "id", id, "err", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	s.misses.Add(1)

	// 3) Populate the cache for next time (best effort).
	if err := s.cache.Set(cacheKey(id), data, s.cacheTTL); err != nil {
		s.log.Warn("cache set failed", "id", id, "err", err)
	}
	s.writePhoto(w, data, "MISS")
}

func (s *Server) writePhoto(w http.ResponseWriter, data []byte, cacheStatus string) {
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Cache", cacheStatus)
	w.Write(data)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.store.Delete(id)
	switch {
	case errors.Is(err, ErrInvalidID):
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		s.log.Error("store delete", "id", id, "err", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if err := s.cache.Delete(cacheKey(id)); err != nil {
		s.log.Warn("cache delete failed", "id", id, "err", err)
	}
	s.deletes.Add(1)
	w.WriteHeader(http.StatusNoContent)
}
