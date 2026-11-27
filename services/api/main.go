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

	"github.com/islamfaysalfouad/haystack-lab/services/api/internal/api"
	"github.com/islamfaysalfouad/haystack-lab/services/api/internal/mongodir"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	fatal := func(msg string, err error) { log.Error(msg, "err", err); os.Exit(1) }

	addr := env("LISTEN_ADDR", ":8080")
	mongoURI := env("MONGO_URI", "mongodb://localhost:27017")
	redisAddr := env("REDIS_ADDR", "") // directory cache; empty = disabled
	cfg := api.Config{
		PhotoStoreURL: env("PHOTOSTORE_URL", "http://localhost:8081"),
		CacheTTL:      time.Duration(envInt("CACHE_TTL_SECONDS", 300)) * time.Second,
		MaxBytes:      int64(envInt("MAX_PHOTO_BYTES", 10<<20)),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	dir, err := mongodir.New(initCtx, mongoURI, env("MONGO_DB", "haystack"))
	cancel()
	if err != nil {
		fatal("connect mongodb", err)
	}
	defer dir.Close(context.Background())

	var cache api.Cache = api.NoopCache{}
	if redisAddr != "" {
		rc, err := api.NewRedisCache(redisAddr, 16)
		if err != nil {
			fatal("connect redis", err)
		}
		defer rc.Close()
		cache = rc
	} else {
		log.Warn("REDIS_ADDR not set: directory cache disabled")
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           api.New(dir, cache, cfg, log).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		srv.Shutdown(sctx)
	}()

	log.Info("api listening", "addr", addr, "photostore", cfg.PhotoStoreURL, "redis", redisAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fatal("server", err)
	}
	log.Info("shutdown complete")
}
