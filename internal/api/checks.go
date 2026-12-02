package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

// checkInput is the body accepted by POST /api/checks and PUT /api/checks/{id}.
//
// Enabled is a *bool (pointer to bool) so the handler can tell "not sent"
// (nil, use the default true) from "sent as false".
type checkInput struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	IntervalSeconds int    `json:"interval_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	ExpectedStatus  int    `json:"expected_status"`
	Enabled         *bool  `json:"enabled"`
}

// toCheck applies the schema defaults and validates the input.
func (in checkInput) toCheck() (store.Check, error) {
	c := model.Check{
		Name:            in.Name,
		URL:             in.URL,
		IntervalSeconds: in.IntervalSeconds,
		TimeoutSeconds:  in.TimeoutSeconds,
		ExpectedStatus:  in.ExpectedStatus,
	}
	c.Defaults()
	if err := c.Validate(); err != nil {
		return store.Check{}, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	return store.Check{Check: c, Enabled: enabled}, nil
}

// GET /api/checks
func (s *Server) listChecks(w http.ResponseWriter, r *http.Request) {
	checks, err := s.store.ListChecks(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

// POST /api/checks
func (s *Server) createCheck(w http.ResponseWriter, r *http.Request) {
	var in checkInput
	if !decodeJSON(w, r, &in) {
		return
	}

	c, err := in.toCheck()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	id, err := s.store.CreateCheck(r.Context(), c)
	if err != nil {
		internalError(w, err)
		return
	}

	created, err := s.store.GetCheck(r.Context(), id)
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, created)
}

// PUT /api/checks/{id}
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	var in checkInput
	if !decodeJSON(w, r, &in) {
		return
	}

	c, err := in.toCheck()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	c.ID = id

	if err := s.store.UpdateCheck(r.Context(), c); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "check not found")
			return
		}
		internalError(w, err)
		return
	}

	updated, err := s.store.GetCheck(r.Context(), id)
	if err != nil {
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

// DELETE /api/checks/{id}
func (s *Server) deleteCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	if err := s.store.DeleteCheck(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "check not found")
			return
		}
		internalError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// PUT /api/checks/{id}/agents replaces the check's assignments.
func (s *Server) setCheckAgents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	var in struct {
		AgentIDs []int64 `json:"agent_ids"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}

	if _, err := s.store.GetCheck(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "check not found")
			return
		}
		internalError(w, err)
		return
	}

	// Reject unknown agents before changing anything, so the caller gets a
	// clear message instead of a foreign key error.
	for _, agentID := range in.AgentIDs {
		exists, err := s.store.AgentExists(r.Context(), agentID)
		if err != nil {
			internalError(w, err)
			return
		}
		if !exists {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown agent id %d", agentID))
			return
		}
	}

	if err := s.store.SetCheckAgents(r.Context(), id, in.AgentIDs); err != nil {
		internalError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
