package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

// An agent is online if it checked in within this window (PROJECT.md section 8).
const onlineWindow = 90 * time.Second

// agentResponse adds the computed online flag to the stored row.
type agentResponse struct {
	store.Agent
	Online bool `json:"online"`
}

// createAgentResponse is the only time the key is ever visible.
type createAgentResponse struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

// GET /api/agents
func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.ListAgents(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}

	out := make([]agentResponse, 0, len(agents))
	for _, a := range agents {
		out = append(out, agentResponse{Agent: a, Online: isOnline(a.LastSeen)})
	}

	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

// POST /api/agents
func (s *Server) createAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	key, err := newAgentKey()
	if err != nil {
		internalError(w, err)
		return
	}

	// Only the hash is stored. The key goes back to the caller once and can
	// never be recovered from the database.
	sum := sha256.Sum256([]byte(key))
	id, err := s.store.CreateAgent(r.Context(), name, hex.EncodeToString(sum[:]))
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "agent name already in use")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, createAgentResponse{ID: id, Name: name, Key: key})
}

// DELETE /api/agents/{id}
func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	if err := s.store.DeleteAgent(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "agent not found")
			return
		}
		internalError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// newAgentKey makes 32 random bytes and returns them hex-encoded (64 chars).
func newAgentKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return hex.EncodeToString(b), nil
}

// isOnline reports whether the last_seen timestamp is recent enough.
func isOnline(lastSeen string) bool {
	if lastSeen == "" {
		return false
	}

	t, err := time.Parse(time.RFC3339, lastSeen)
	if err != nil {
		return false
	}

	return time.Since(t) < onlineWindow
}
