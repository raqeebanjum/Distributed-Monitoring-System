package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	listenAddr := envOr("LISTEN_ADDR", ":8080")
	upstreamURL := envOr("UPSTREAM_URL", "http://server:6767")
	ratePerMinute := intEnv("RATE_PER_MINUTE", 120)
	loginPerMinute := intEnv("LOGIN_RATE_PER_MINUTE", 5)
	trustProxy := os.Getenv("TRUST_PROXY") == "true"

	g, err := New(upstreamURL, ratePerMinute, loginPerMinute, trustProxy, log)
	if err != nil {
		log.Error("gateway configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		g.CleanupLoop(ctx)
	}()

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           g.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("shutdown", "err", err)
		}
	}()

	log.Info("gateway listening", "addr", listenAddr, "upstream", upstreamURL)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("gateway stopped", "err", err)
		os.Exit(1)
	}

	stop()
	<-cleanupDone
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}

	return fallback
}

func intEnv(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}

	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		fmt.Fprintf(os.Stderr, "gateway: %s must be a positive whole number, got %q\n", name, raw)
		os.Exit(1)
	}

	return n
}
