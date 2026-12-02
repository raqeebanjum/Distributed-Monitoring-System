package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

// agentOnly wraps an agent handler with bearer-key authentication.
//
// It is a middleware written as a function that returns a handler function:
// "next" is the real handler, and the returned closure runs it only after the
// key checks out. The agent row is passed on so the handler does not look it
// up a second time.
func (s *Server) agentOnly(next func(http.ResponseWriter, *http.Request, store.Agent)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !found || key == "" {
			writeError(w, http.StatusUnauthorized, "missing agent key")
			return
		}

		sum := sha256.Sum256([]byte(key))
		agent, err := s.store.GetAgentByKeyHash(r.Context(), hex.EncodeToString(sum[:]))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unknown agent key")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}

		next(w, r, agent)
	}
}

// GET /api/agent/checks
func (s *Server) agentChecks(w http.ResponseWriter, r *http.Request, agent store.Agent) {
	// Polling counts as a sign of life.
	if err := s.store.TouchAgent(r.Context(), agent.ID); err != nil {
		internalError(w, err)
		return
	}

	checks, err := s.store.ListChecksForAgent(r.Context(), agent.ID)
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

// POST /api/agent/results
func (s *Server) agentResults(w http.ResponseWriter, r *http.Request, agent store.Agent) {
	var in struct {
		CheckID    int64  `json:"check_id"`
		CheckedAt  string `json:"checked_at"`
		OK         bool   `json:"ok"`
		StatusCode int    `json:"status_code"`
		LatencyMS  int64  `json:"latency_ms"`
		Error      string `json:"error"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}

	if in.CheckID <= 0 {
		writeError(w, http.StatusBadRequest, "check_id is required")
		return
	}
	// Parse the timestamp and store it as UTC, so every checked_at in the
	// database sorts and compares correctly no matter what offset the agent
	// sent.
	checkedAt, err := time.Parse(time.RFC3339, in.CheckedAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "checked_at must be an RFC 3339 timestamp")
		return
	}
	if in.StatusCode < 0 || in.StatusCode > 599 {
		writeError(w, http.StatusBadRequest, "status_code must be between 0 and 599")
		return
	}
	if in.LatencyMS < 0 {
		writeError(w, http.StatusBadRequest, "latency_ms must not be negative")
		return
	}

	assigned, err := s.store.CheckAssignedToAgent(r.Context(), in.CheckID, agent.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	if !assigned {
		writeError(w, http.StatusForbidden, "check is not assigned to this agent")
		return
	}

	err = s.store.InsertResult(r.Context(), agent.ID, model.Result{
		CheckID:    in.CheckID,
		CheckedAt:  checkedAt.UTC().Format(time.RFC3339),
		OK:         in.OK,
		StatusCode: in.StatusCode,
		LatencyMS:  in.LatencyMS,
		Error:      in.Error,
	})
	if err != nil {
		internalError(w, err)
		return
	}

	// Recompute this check's state now. The result is already stored, so a
	// state error is logged instead of failing the agent's request.
	if err := s.sched.AfterResult(r.Context(), in.CheckID); err != nil {
		slog.Error("recompute check state", "check_id", in.CheckID, "err", err)
	}

	w.WriteHeader(http.StatusNoContent)
}

// POST /api/agent/heartbeat
func (s *Server) agentHeartbeat(w http.ResponseWriter, r *http.Request, agent store.Agent) {
	var in struct {
		AgentVersion string `json:"agent_version"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}

	// The version is accepted but not stored in v0.1.
	if err := s.store.TouchAgent(r.Context(), agent.ID); err != nil {
		internalError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
