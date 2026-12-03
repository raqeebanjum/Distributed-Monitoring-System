// Package api serves the JSON API.
//
// Phase 2 has no admin authentication yet. The server therefore listens on
// 127.0.0.1 only (see cmd/server), and the admin endpoints must not be exposed
// to the network until Phase 6 adds the session cookie.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/scheduler"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

// maxBodyBytes caps request bodies. These JSON documents are tiny.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server holds what the handlers need.
type Server struct {
	store *store.Store
	sched *scheduler.Scheduler
	admin *auth.Admin
}

// New returns an API server that reads and writes through st, asks sched to
// recompute check state after each result, and protects admin routes with the
// session cookie.
func New(st *store.Store, sched *scheduler.Scheduler, admin *auth.Admin) *Server {
	return &Server{store: st, sched: sched, admin: admin}
}

// Handler builds the router.
//
// The "METHOD /path" patterns and the {id} placeholders are matched by the
// standard library mux (Go 1.22 and newer); PathValue reads them back.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Admin endpoints. adminOnly checks the signed session cookie and answers
	// 401 when it is missing or invalid.
	mux.Handle("GET /api/checks", s.adminOnly(s.listChecks))
	mux.Handle("POST /api/checks", s.adminOnly(s.createCheck))
	mux.Handle("PUT /api/checks/{id}", s.adminOnly(s.updateCheck))
	mux.Handle("DELETE /api/checks/{id}", s.adminOnly(s.deleteCheck))
	mux.Handle("PUT /api/checks/{id}/agents", s.adminOnly(s.setCheckAgents))

	mux.Handle("GET /api/agents", s.adminOnly(s.listAgents))
	mux.Handle("POST /api/agents", s.adminOnly(s.createAgent))
	mux.Handle("DELETE /api/agents/{id}", s.adminOnly(s.deleteAgent))

	// Agent endpoints. agentOnly checks the bearer key first and passes the
	// agent it found to the handler.
	mux.HandleFunc("GET /api/agent/checks", s.agentOnly(s.agentChecks))
	mux.HandleFunc("POST /api/agent/results", s.agentOnly(s.agentResults))
	mux.HandleFunc("POST /api/agent/heartbeat", s.agentOnly(s.agentHeartbeat))

	return mux
}

// adminOnly wraps one admin handler with the session check.
func (s *Server) adminOnly(h http.HandlerFunc) http.Handler {
	return s.admin.RequireAPI(h)
}

// writeJSON writes v as the response body with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write json response", "err", err)
	}
}

// writeError uses the error shape from PROJECT.md section 8.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// internalError logs the real error but hides it from the client.
func internalError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// decodeJSON reads one JSON object from the body and answers 400 if it cannot.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}

	return true
}

// pathID parses the {id} placeholder and answers 400 if it is not a positive
// whole number.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}

	return id, true
}
