package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	srv, err := New(st, "http://example.test")
	if err != nil {
		t.Fatalf("new web server: %v", err)
	}

	return srv, st
}

func postForm(t *testing.T, srv *Server, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	return rec
}

func get(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	return rec
}

func mustCreateCheck(t *testing.T, st *store.Store, name string) int64 {
	t.Helper()

	id, err := st.CreateCheck(context.Background(), store.Check{
		Check: model.Check{
			Name:            name,
			URL:             "https://example.com",
			IntervalSeconds: 60,
			TimeoutSeconds:  10,
			ExpectedStatus:  200,
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("create check: %v", err)
	}

	return id
}

func TestCreateCheckFromForm(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	agentID, err := st.CreateAgent(ctx, "home", "hash")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	form := url.Values{
		"name":             {"example"},
		"url":              {"https://example.com"},
		"interval_seconds": {"30"},
		"timeout_seconds":  {"5"},
		"expected_status":  {"204"},
		"agent_ids":        {strconv.FormatInt(agentID, 10)},
	}
	rec := postForm(t, srv, "/checks", form)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d (body %s)", rec.Code, http.StatusSeeOther, rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc != "/checks" {
		t.Errorf("Location = %q, want /checks", loc)
	}

	checks, err := st.ListChecks(ctx)
	if err != nil {
		t.Fatalf("list checks: %v", err)
	}
	if len(checks) != 1 {
		t.Fatalf("checks = %+v, want one", checks)
	}

	c := checks[0]
	if c.Name != "example" || c.IntervalSeconds != 30 || c.ExpectedStatus != 204 || !c.Enabled {
		t.Errorf("stored check = %+v, want example/30/204/enabled", c)
	}
	if len(c.AgentIDs) != 1 || c.AgentIDs[0] != agentID {
		t.Errorf("agent ids = %v, want [%d]", c.AgentIDs, agentID)
	}

	// The checks page must render the edit modal with the assignment checked.
	page := get(t, srv, "/checks")
	body := page.Body.String()
	if !strings.Contains(body, `id="edit-check-1"`) {
		t.Error("checks page has no edit modal for the check")
	}
	if !strings.Contains(body, "home") {
		t.Error("checks page does not show the assigned agent name")
	}
}

func TestCreateCheckWithBadInputRedirectsWithError(t *testing.T) {
	srv, st := newTestServer(t)

	rec := postForm(t, srv, "/checks", url.Values{
		"name": {"example"},
		"url":  {"not-a-url"},
	})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/checks?error=") {
		t.Errorf("Location = %q, want /checks?error=...", loc)
	}

	checks, err := st.ListChecks(context.Background())
	if err != nil {
		t.Fatalf("list checks: %v", err)
	}
	if len(checks) != 0 {
		t.Errorf("invalid form stored %d checks, want 0", len(checks))
	}
}

func TestCreateAgentShowsCommandOnce(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := postForm(t, srv, "/agents", url.Values{"name": {"home"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "docker run -d --name monitor-agent") {
		t.Fatal("creation response does not contain the agent command")
	}
	if strings.Count(body, "AGENT_KEY=") != 1 {
		t.Errorf("AGENT_KEY appears %d times, want 1", strings.Count(body, "AGENT_KEY="))
	}
	if !strings.Contains(body, "SERVER_URL=http://example.test") {
		t.Error("command does not use PUBLIC_URL")
	}

	keyPattern := regexp.MustCompile(`-e AGENT_KEY=([0-9a-f]{64})`)
	if match := keyPattern.FindStringSubmatch(body); match == nil {
		t.Error("command does not contain a 64-character hex key")
	}

	// A later page load must not contain the key again.
	page := get(t, srv, "/agents")
	if strings.Contains(page.Body.String(), "AGENT_KEY=") {
		t.Error("agent key leaked on a later page load")
	}
}

func TestDashboardShowsStateAndLastResult(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	checkID := mustCreateCheck(t, st, "example")
	if err := st.SetCheckState(ctx, checkID, "up", "2026-01-01T12:00:00Z"); err != nil {
		t.Fatalf("set state: %v", err)
	}

	agentID, err := st.CreateAgent(ctx, "home", "hash")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := st.InsertResult(ctx, agentID, model.Result{
		CheckID:    checkID,
		CheckedAt:  "2026-01-01T12:00:00Z",
		OK:         true,
		StatusCode: 200,
		LatencyMS:  42,
	}); err != nil {
		t.Fatalf("insert result: %v", err)
	}

	rec := get(t, srv, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	body := rec.Body.String()
	for _, want := range []string{"example", "badge-success", "42 ms", `id="checks-table"`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard is missing %q", want)
		}
	}
}

func TestDashboardPartialRefreshesItself(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := get(t, srv, "/partials/dashboard-table")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `hx-trigger="every 5s"`) {
		t.Error("partial does not keep polling with htmx")
	}
	if strings.Contains(body, "<html") {
		t.Error("partial returned a full page instead of just the table")
	}
}

func TestDeleteCheckFromForm(t *testing.T) {
	srv, st := newTestServer(t)
	checkID := mustCreateCheck(t, st, "example")

	rec := postForm(t, srv, "/checks/"+strconv.FormatInt(checkID, 10)+"/delete", url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}

	checks, err := st.ListChecks(context.Background())
	if err != nil {
		t.Fatalf("list checks: %v", err)
	}
	if len(checks) != 0 {
		t.Errorf("checks = %+v after delete, want none", checks)
	}
}
