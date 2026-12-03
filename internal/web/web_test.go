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
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

const (
	testAdminUser = "admin"
	testAdminPass = "password"
)

func testAdmin() *auth.Admin {
	return auth.NewAdmin(testAdminUser, testAdminPass, "0123456789abcdef0123456789abcdef")
}

func sessionCookie() *http.Cookie {
	admin := testAdmin()
	token, expiry := admin.NewSession(time.Now())
	return admin.Cookie(token, expiry, false)
}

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

	srv, err := New(st, "http://example.test", testAdmin(), false)
	if err != nil {
		t.Fatalf("new web server: %v", err)
	}

	return srv, st
}

func postForm(t *testing.T, srv *Server, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return doPost(t, srv, path, form, true)
}

func postFormNoCookie(t *testing.T, srv *Server, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	return doPost(t, srv, path, form, false)
}

func doPost(t *testing.T, srv *Server, path string, form url.Values, withCookie bool) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if withCookie {
		req.AddCookie(sessionCookie())
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	return rec
}

func get(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	return doGet(t, srv, path, true)
}

func getNoCookie(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	return doGet(t, srv, path, false)
}

func doGet(t *testing.T, srv *Server, path string, withCookie bool) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if withCookie {
		req.AddCookie(sessionCookie())
	}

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

// Every page and every action is closed without a session cookie.
func TestPagesRequireLogin(t *testing.T) {
	srv, st := newTestServer(t)

	for _, path := range []string{"/", "/checks", "/agents", "/partials/dashboard-table"} {
		rec := getNoCookie(t, srv, path)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, http.StatusSeeOther)
		}
		if loc := rec.Header().Get("Location"); loc != "/login" {
			t.Errorf("GET %s: Location = %q, want /login", path, loc)
		}
	}

	rec := postFormNoCookie(t, srv, "/checks", url.Values{
		"name": {"example"},
		"url":  {"https://example.com"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /checks: status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("POST /checks: Location = %q, want /login", loc)
	}

	checks, err := st.ListChecks(context.Background())
	if err != nil {
		t.Fatalf("list checks: %v", err)
	}
	if len(checks) != 0 {
		t.Errorf("unauthenticated POST created %d checks", len(checks))
	}
}

func TestLoginFlow(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := getNoCookie(t, srv, "/login")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login: status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Sign in") {
		t.Error("login page has no form")
	}

	// Wrong password: 401, an error message, and no cookie.
	rec = postFormNoCookie(t, srv, "/login", url.Values{
		"username": {testAdminUser},
		"password": {"wrong"},
	})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: status = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Wrong username or password.") {
		t.Error("wrong password did not show the error message")
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			t.Error("failed login set a session cookie")
		}
	}

	// Correct password: 303 to the dashboard and a session cookie.
	rec = postFormNoCookie(t, srv, "/login", url.Values{
		"username": {testAdminUser},
		"password": {testAdminPass},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("correct password: status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/" {
		t.Errorf("correct password: Location = %q, want /", loc)
	}

	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			session = c
		}
	}
	if session == nil {
		t.Fatal("login did not set a session cookie")
	}
	if !session.HttpOnly || session.Path != "/" || session.SameSite != http.SameSiteLaxMode || session.Secure {
		t.Errorf("cookie flags = %+v, want HttpOnly, Path=/, SameSite=Lax, not Secure", session)
	}
	if session.MaxAge != 24*60*60 {
		t.Errorf("MaxAge = %d, want 86400", session.MaxAge)
	}

	// The cookie grants access to the dashboard.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(session)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("dashboard with cookie: status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Dashboard") {
		t.Error("dashboard with cookie did not render the page")
	}
}

func TestLogoutClearsCookie(t *testing.T) {
	srv, _ := newTestServer(t)

	rec := postFormNoCookie(t, srv, "/logout", url.Values{})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want /login", loc)
	}

	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			session = c
		}
	}
	if session == nil {
		t.Fatal("logout did not set a session cookie")
	}
	if session.Value != "" || session.MaxAge != -1 {
		t.Errorf("logout cookie = %+v, want empty value and MaxAge -1", session)
	}
}
