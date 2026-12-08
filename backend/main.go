// TODO backend microservice (Go).
//
// REST API over PostgreSQL. Database credentials are NOT baked into the image
// or passed as plain Kubernetes env vars: on VKS they are rendered as files
// into /vault/secrets/ by the Vault Injector add-on, which pulls them from the
// VCF Secret Store Service on the Supervisor.
//
// Credentials are re-read from those files every time the pool opens a new
// connection, so a password rotated in the Secret Store (and re-rendered by
// the Vault Agent sidecar) is picked up without a restart.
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

type config struct {
	Port       string
	SecretsDir string
	DBHost     string
	DBPort     int
	DBName     string
	DBSSLMode  string
	PoolMin    int32
	PoolMax    int32
}

func loadConfig() config {
	return config{
		Port:       getenv("PORT", "8000"),
		SecretsDir: getenv("SECRETS_DIR", "/vault/secrets"),
		DBHost:     getenv("DB_HOST", "todo-db"),
		DBPort:     getenvInt("DB_PORT", 5432),
		DBName:     getenv("DB_NAME", "todos"),
		DBSSLMode:  getenv("DB_SSLMODE", "disable"),
		PoolMin:    int32(getenvInt("DB_POOL_MIN", 1)),
		PoolMax:    int32(getenvInt("DB_POOL_MAX", 10)),
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()}))
	slog.SetDefault(logger)

	cfg := loadConfig()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Fail fast if no credentials are present at all (bad injection config).
	if _, src, err := loadCredentials(cfg.SecretsDir); err != nil {
		slog.Error("database credentials unavailable", "err", err)
		os.Exit(1)
	} else {
		slog.Info("database credentials found", "source", src)
	}

	store, err := newPGStore(ctx, cfg)
	if err != nil {
		slog.Error("cannot create database pool", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           newServer(store).routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		slog.Info("todo-backend listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
		slog.Warn("ignoring non-integer env var", "key", key, "value", v)
	}
	return def
}

func logLevel() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(getenv("LOG_LEVEL", "INFO"))); err != nil {
		return slog.LevelInfo
	}
	return l
}
