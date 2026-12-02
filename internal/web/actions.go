package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

func (s *Server) handleCreateCheck(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}

	c, err := checkFromForm(r)
	if err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}

	agentIDs, err := parseAgentIDs(r)
	if err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}
	if !s.validateAgents(w, r, agentIDs) {
		return
	}

	id, err := s.store.CreateCheck(r.Context(), store.Check{Check: c, Enabled: true})
	if err != nil {
		s.internal(w, err)
		return
	}

	if err := s.store.SetCheckAgents(r.Context(), id, agentIDs); err != nil {
		s.internal(w, err)
		return
	}

	http.Redirect(w, r, "/checks", http.StatusSeeOther)
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	if err := r.ParseForm(); err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}

	existing, err := s.store.GetCheck(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.redirectError(w, r, "/checks", errors.New("check not found"))
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}

	c, err := checkFromForm(r)
	if err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}
	c.ID = id

	agentIDs, err := parseAgentIDs(r)
	if err != nil {
		s.redirectError(w, r, "/checks", err)
		return
	}
	if !s.validateAgents(w, r, agentIDs) {
		return
	}

	// The web form has no enabled switch, so keep whatever the check had.
	err = s.store.UpdateCheck(r.Context(), store.Check{Check: c, Enabled: existing.Enabled})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.redirectError(w, r, "/checks", errors.New("check not found"))
			return
		}
		s.internal(w, err)
		return
	}

	if err := s.store.SetCheckAgents(r.Context(), id, agentIDs); err != nil {
		s.internal(w, err)
		return
	}

	http.Redirect(w, r, "/checks", http.StatusSeeOther)
}

func (s *Server) handleDeleteCheck(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	if err := s.store.DeleteCheck(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.redirectError(w, r, "/checks", errors.New("check not found"))
			return
		}
		s.internal(w, err)
		return
	}

	http.Redirect(w, r, "/checks", http.StatusSeeOther)
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.redirectError(w, r, "/agents", err)
		return
	}

	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" {
		s.redirectError(w, r, "/agents", errors.New("name is required"))
		return
	}

	key, err := auth.NewAgentKey()
	if err != nil {
		s.internal(w, err)
		return
	}

	_, err = s.store.CreateAgent(r.Context(), name, auth.HashAgentKey(key))
	if errors.Is(err, store.ErrConflict) {
		s.redirectError(w, r, "/agents", errors.New("agent name already in use"))
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}

	// Render the page with the command in a modal. The key is in this response
	// only; a later page load does not contain it.
	data, err := s.agentsData(r.Context(), "", name, s.agentCommand(key))
	if err != nil {
		s.internal(w, err)
		return
	}

	s.render(w, http.StatusOK, "agents", data)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}

	if err := s.store.DeleteAgent(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.redirectError(w, r, "/agents", errors.New("agent not found"))
			return
		}
		s.internal(w, err)
		return
	}

	http.Redirect(w, r, "/agents", http.StatusSeeOther)
}

// checkFromForm reads and validates the fields shared by the add and edit
// forms.
func checkFromForm(r *http.Request) (model.Check, error) {
	interval, err := intField(r, "interval_seconds")
	if err != nil {
		return model.Check{}, err
	}
	timeout, err := intField(r, "timeout_seconds")
	if err != nil {
		return model.Check{}, err
	}
	expected, err := intField(r, "expected_status")
	if err != nil {
		return model.Check{}, err
	}

	c := model.Check{
		Name:            strings.TrimSpace(r.PostForm.Get("name")),
		URL:             strings.TrimSpace(r.PostForm.Get("url")),
		IntervalSeconds: interval,
		TimeoutSeconds:  timeout,
		ExpectedStatus:  expected,
	}
	c.Defaults()
	if err := c.Validate(); err != nil {
		return model.Check{}, err
	}

	return c, nil
}

// intField returns zero for an empty field, which Defaults then fills in.
func intField(r *http.Request, name string) (int, error) {
	raw := r.PostForm.Get(name)
	if raw == "" {
		return 0, nil
	}

	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}

	return n, nil
}

func parseAgentIDs(r *http.Request) ([]int64, error) {
	ids := make([]int64, 0, len(r.PostForm["agent_ids"]))
	for _, raw := range r.PostForm["agent_ids"] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("invalid agent selection")
		}
		ids = append(ids, id)
	}

	return ids, nil
}

// validateAgents catches an agent that was deleted between page load and
// submit, so the caller gets a readable message instead of a foreign-key error.
func (s *Server) validateAgents(w http.ResponseWriter, r *http.Request, ids []int64) bool {
	for _, id := range ids {
		exists, err := s.store.AgentExists(r.Context(), id)
		if err != nil {
			s.internal(w, err)
			return false
		}
		if !exists {
			s.redirectError(w, r, "/checks", fmt.Errorf("agent %d no longer exists", id))
			return false
		}
	}

	return true
}

// agentCommand builds the copy-paste command shown once after creation.
func (s *Server) agentCommand(key string) string {
	return fmt.Sprintf(
		"docker run -d --name monitor-agent --restart unless-stopped \\\n"+
			"  -e SERVER_URL=%s \\\n"+
			"  -e AGENT_KEY=%s \\\n"+
			"  ghcr.io/raqeebanjum/distributed-monitoring-system-agent:latest",
		s.publicURL, key)
}

func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, path string, err error) {
	http.Redirect(w, r, path+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	slog.Error("web request failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, false
	}

	return id, true
}
