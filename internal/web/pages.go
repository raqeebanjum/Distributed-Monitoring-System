package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/scheduler"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

type dashboardPage struct {
	Title        string
	Nav          string
	Up           int
	Down         int
	AgentsOnline int
	Checks       []dashboardRow
}

type dashboardRow struct {
	ID         int64
	Name       string
	URL        string
	State      string
	HasResult  bool
	LastResult string
	LatencyMS  int64
}

type checksPage struct {
	Title  string
	Nav    string
	Error  string
	Checks []checkView
	Agents []store.Agent
}

// checkView adds the display-only fields the checks page needs. It embeds
// store.CheckWithState, so .ID, .URL, .State and friends work in the template.
type checkView struct {
	store.CheckWithState
	AgentNames string
	Choices    []agentChoice
}

type agentChoice struct {
	ID      int64
	Name    string
	Checked bool
}

type agentsPage struct {
	Title        string
	Nav          string
	Error        string
	Agents       []agentRow
	NewAgentName string
	NewCommand   string
}

type agentRow struct {
	ID       int64
	Name     string
	Online   bool
	LastSeen string
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	data, err := s.dashboardData(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}

	s.render(w, http.StatusOK, "dashboard", data)
}

func (s *Server) handleDashboardTable(w http.ResponseWriter, r *http.Request) {
	data, err := s.dashboardData(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}

	s.renderPartial(w, http.StatusOK, "dashboard_table", data)
}

func (s *Server) dashboardData(ctx context.Context) (dashboardPage, error) {
	checks, err := s.store.ListChecks(ctx)
	if err != nil {
		return dashboardPage{}, err
	}

	latest, err := s.store.LatestResults(ctx)
	if err != nil {
		return dashboardPage{}, err
	}

	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return dashboardPage{}, err
	}

	now := time.Now()
	page := dashboardPage{
		Title:  "Dashboard",
		Nav:    "dashboard",
		Checks: make([]dashboardRow, 0, len(checks)),
	}

	for _, a := range agents {
		if scheduler.Online(a.LastSeen, now) {
			page.AgentsOnline++
		}
	}

	for _, c := range checks {
		switch c.State {
		case scheduler.StatusUp:
			page.Up++
		case scheduler.StatusDown:
			page.Down++
		}

		row := dashboardRow{
			ID:    c.ID,
			Name:  c.Name,
			URL:   c.URL,
			State: c.State,
		}
		if lr, ok := latest[c.ID]; ok {
			row.HasResult = true
			row.LastResult = lr.CheckedAt
			row.LatencyMS = lr.LatencyMS
		}
		page.Checks = append(page.Checks, row)
	}

	return page, nil
}

func (s *Server) handleChecks(w http.ResponseWriter, r *http.Request) {
	data, err := s.checksData(r.Context(), r.URL.Query().Get("error"))
	if err != nil {
		s.internal(w, err)
		return
	}

	s.render(w, http.StatusOK, "checks", data)
}

func (s *Server) checksData(ctx context.Context, errMsg string) (checksPage, error) {
	checks, err := s.store.ListChecks(ctx)
	if err != nil {
		return checksPage{}, err
	}

	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return checksPage{}, err
	}

	views := make([]checkView, 0, len(checks))
	for _, c := range checks {
		assigned := make(map[int64]bool, len(c.AgentIDs))
		for _, id := range c.AgentIDs {
			assigned[id] = true
		}

		names := make([]string, 0, len(c.AgentIDs))
		choices := make([]agentChoice, 0, len(agents))
		for _, a := range agents {
			choices = append(choices, agentChoice{
				ID:      a.ID,
				Name:    a.Name,
				Checked: assigned[a.ID],
			})
			if assigned[a.ID] {
				names = append(names, a.Name)
			}
		}

		views = append(views, checkView{
			CheckWithState: c,
			AgentNames:     strings.Join(names, ", "),
			Choices:        choices,
		})
	}

	return checksPage{
		Title:  "Checks",
		Nav:    "checks",
		Error:  errMsg,
		Checks: views,
		Agents: agents,
	}, nil
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	data, err := s.agentsData(r.Context(), r.URL.Query().Get("error"), "", "")
	if err != nil {
		s.internal(w, err)
		return
	}

	s.render(w, http.StatusOK, "agents", data)
}

func (s *Server) agentsData(ctx context.Context, errMsg, newName, newCommand string) (agentsPage, error) {
	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return agentsPage{}, err
	}

	now := time.Now()
	rows := make([]agentRow, 0, len(agents))
	for _, a := range agents {
		rows = append(rows, agentRow{
			ID:       a.ID,
			Name:     a.Name,
			Online:   scheduler.Online(a.LastSeen, now),
			LastSeen: a.LastSeen,
		})
	}

	return agentsPage{
		Title:        "Agents",
		Nav:          "agents",
		Error:        errMsg,
		Agents:       rows,
		NewAgentName: newName,
		NewCommand:   newCommand,
	}, nil
}
