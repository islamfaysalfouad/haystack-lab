package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// Configuration comes from environment variables (12-factor style),
	// so the same binary runs locally, in Docker and on EC2 unchanged.
	addr := env("LISTEN_ADDR", ":8081")
	dataDir := env("DATA_DIR", "./data")
	redisAddr := env("REDIS_ADDR", "") // empty = cache disabled
	ttl := time.Duration(envInt("CACHE_TTL_SECONDS", 300)) * time.Second
	maxBytes := int64(envInt("MAX_PHOTO_BYTES", 10<<20))

	store, err := NewDiskStore(dataDir)
	if err != nil {
		log.Error("init store", "err", err)
		os.Exit(1)
	}

	var cache Cache = NoopCache{}
	if redisAddr != "" {
		rc, err := NewRedisCache(redisAddr, 16)
		if err != nil {
			log.Error("init cache", "err", err)
			os.Exit(1)
		}
		cache = rc
		log.Info("cache enabled", "redis", redisAddr, "ttl", ttl.String())
	} else {
		log.Warn("REDIS_ADDR not set: cache disabled")
	}
	defer cache.Close()

	srv := &http.Server{
		Addr:              addr,
		Handler:           NewServer(store, cache, ttl, maxBytes, log).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	// Graceful shutdown: finish in-flight requests on SIGINT/SIGTERM
	// (docker stop and terraform destroy both send SIGTERM).
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()

	log.Info("photostore listening", "addr", addr, "data_dir", dataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server", "err", err)
		os.Exit(1)
	}
	log.Info("shutdown complete")
}
