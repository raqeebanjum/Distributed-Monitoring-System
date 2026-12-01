// Command server is the central server: API, scheduler, notifier and web UI.
// In Phase 2 it serves the JSON API only.
package main

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/api"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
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

	st, err := store.Open(dbPath)
	if err != nil {
		slog.Error("open database", "path", dbPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	srv := &http.Server{
		Addr:    listenAddr,
		Handler: api.New(st).Handler(),
	}

	slog.Info("server listening", "addr", listenAddr, "db", dbPath)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
