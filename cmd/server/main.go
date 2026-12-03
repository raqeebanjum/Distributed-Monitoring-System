// Command server is the central server: API, scheduler, notifier and web UI.
// For now it serves the JSON API and runs the state scheduler.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/api"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/scheduler"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/web"
)

// Phase 2 has no admin authentication yet, so the server listens on loopback
// only: nothing outside this machine can reach it. A later phase makes the
// address configurable (LISTEN_ADDR) and puts the gateway in front.
const listenAddr = "127.0.0.1:6767"

func main() {
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "/data/monitor.db"
	}

	// PUBLIC_URL is what the generated agent command points at. Behind the
	// gateway that is the gateway's public address (section 10).
	publicURL := os.Getenv("PUBLIC_URL")
	if publicURL == "" {
		publicURL = "http://localhost:8080"
	}

	// The server refuses to start without an admin account and a secret long
	// enough to make guessing a cookie signature pointless.
	adminUser := os.Getenv("ADMIN_USER")
	adminPassword := os.Getenv("ADMIN_PASSWORD")
	sessionSecret := os.Getenv("SESSION_SECRET")

	if adminUser == "" {
		slog.Error("ADMIN_USER is required")
		os.Exit(1)
	}
	if adminPassword == "" {
		slog.Error("ADMIN_PASSWORD is required")
		os.Exit(1)
	}
	if len(sessionSecret) < 32 {
		slog.Error("SESSION_SECRET is required and must be at least 32 characters")
		os.Exit(1)
	}

	cookieSecure := os.Getenv("COOKIE_SECURE") == "true"
	admin := auth.NewAdmin(adminUser, adminPassword, sessionSecret)

	st, err := store.Open(dbPath)
	if err != nil {
		slog.Error("open database", "path", dbPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	// A context that is cancelled on Ctrl-C or SIGTERM. It stops the cleanup
	// loop and triggers the graceful HTTP shutdown below.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sched := scheduler.New(st)

	webServer, err := web.New(st, publicURL, admin, cookieSecure)
	if err != nil {
		slog.Error("load templates", "err", err)
		os.Exit(1)
	}

	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		sched.CleanupLoop(ctx)
	}()

	// One mux in front: /api/ goes to the JSON API, everything else to the
	// HTML pages. Go's mux picks the longest matching pattern.
	handler := http.NewServeMux()
	handler.Handle("/api/", api.New(st, sched, admin).Handler())
	handler.Handle("/", webServer.Handler())

	srv := &http.Server{
		Addr:    listenAddr,
		Handler: handler,
	}

	go func() {
		<-ctx.Done()
		// Give in-flight requests a few seconds to finish.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("shutdown", "err", err)
		}
	}()

	slog.Info("server listening", "addr", listenAddr, "db", dbPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}

	// Wait for the cleanup loop to notice the cancelled context before the
	// deferred Close closes the database.
	stop()
	<-cleanupDone
}
