package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/scheduler"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
)

const (
	testAdminUser = "admin"
	testAdminPass = "password"
)

func testAdmin() *auth.Admin {
	return auth.NewAdmin(testAdminUser, testAdminPass, "0123456789abcdef0123456789abcdef")
}

// newTestHandler returns a handler backed by a fresh temporary database.
func newTestHandler(t *testing.T) http.Handler {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	return New(st, scheduler.New(st, nil), testAdmin()).Handler()
}

// call sends one request with a valid admin session cookie and returns the
// recorder. key is sent as a bearer token when it is not empty; body is sent
// as JSON when it is not nil.
func call(t *testing.T, h http.Handler, method, path, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, h, method, path, key, body, true)
}

// callNoCookie is the same but without the session cookie, for testing
// unauthenticated access and the agent endpoints.
func callNoCookie(t *testing.T, h http.Handler, method, path, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, h, method, path, key, body, false)
}

func do(t *testing.T, h http.Handler, method, path, key string, body any, withCookie bool) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	}

	req := httptest.NewRequest(method, path, reader)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if withCookie {
		admin := testAdmin()
		token, expiry := admin.NewSession(time.Now())
		req.AddCookie(admin.Cookie(token, expiry, false))
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

// decode reads a JSON response body into v.
func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()

	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}

// TestAgentCheckFlow walks through the Phase 2 done-criterion: create an agent
// and a check, assign them, fetch the check with the agent's key, post a
// result, and reject a wrong key and an unassigned agent.
func TestAgentCheckFlow(t *testing.T) {
	h := newTestHandler(t)

	// Create an agent. The key is only ever shown in this response.
	rec := call(t, h, "POST", "/api/agents", "", map[string]string{"name": "home"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent: code %d, body %s", rec.Code, rec.Body)
	}
	var agent struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	decode(t, rec, &agent)
	if agent.Name != "home" {
		t.Errorf("agent name = %q, want home", agent.Name)
	}
	if len(agent.Key) != 64 {
		t.Errorf("key length = %d, want 64 hex characters", len(agent.Key))
	}

	// A wrong key gets 401.
	rec = call(t, h, "GET", "/api/agent/checks", "not-a-real-key", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong key: code %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	// Create a check without optional fields: the defaults must be applied.
	rec = call(t, h, "POST", "/api/checks", "", map[string]any{
		"name": "example",
		"url":  "http://example.com",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create check: code %d, body %s", rec.Code, rec.Body)
	}
	var check struct {
		ID              int64 `json:"id"`
		IntervalSeconds int   `json:"interval_seconds"`
		TimeoutSeconds  int   `json:"timeout_seconds"`
		ExpectedStatus  int   `json:"expected_status"`
		Enabled         bool  `json:"enabled"`
	}
	decode(t, rec, &check)
	if check.IntervalSeconds != 60 || check.TimeoutSeconds != 10 || check.ExpectedStatus != 200 || !check.Enabled {
		t.Errorf("defaults = %+v, want 60/10/200/true", check)
	}

	// Assign the check to the agent.
	rec = call(t, h, "PUT", fmt.Sprintf("/api/checks/%d/agents", check.ID), "", map[string]any{
		"agent_ids": []int64{agent.ID},
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("assign: code %d, body %s", rec.Code, rec.Body)
	}

	// The agent now sees the check.
	rec = call(t, h, "GET", "/api/agent/checks", agent.Key, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("agent checks: code %d, body %s", rec.Code, rec.Body)
	}
	var list struct {
		Checks []model.Check `json:"checks"`
	}
	decode(t, rec, &list)
	if len(list.Checks) != 1 || list.Checks[0].ID != check.ID {
		t.Fatalf("agent checks = %+v, want one check with id %d", list.Checks, check.ID)
	}

	// Post a result.
	rec = call(t, h, "POST", "/api/agent/results", agent.Key, map[string]any{
		"check_id":    check.ID,
		"checked_at":  "2026-01-01T12:00:00Z",
		"ok":          true,
		"status_code": 200,
		"latency_ms":  123,
		"error":       "",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("post result: code %d, body %s", rec.Code, rec.Body)
	}

	// A second agent is not assigned to the check, so its result is refused.
	rec = call(t, h, "POST", "/api/agents", "", map[string]string{"name": "other"})
	var other struct {
		ID  int64  `json:"id"`
		Key string `json:"key"`
	}
	decode(t, rec, &other)

	rec = call(t, h, "POST", "/api/agent/results", other.Key, map[string]any{
		"check_id":    check.ID,
		"checked_at":  "2026-01-01T12:00:00Z",
		"ok":          true,
		"status_code": 200,
		"latency_ms":  10,
	})
	if rec.Code != http.StatusForbidden {
		t.Errorf("unassigned agent: code %d, want %d", rec.Code, http.StatusForbidden)
	}

	// The admin list shows the state and the assigned agent.
	rec = call(t, h, "GET", "/api/checks", "", nil)
	var checks struct {
		Checks []struct {
			ID       int64   `json:"id"`
			State    string  `json:"state"`
			AgentIDs []int64 `json:"agent_ids"`
		} `json:"checks"`
	}
	decode(t, rec, &checks)
	if len(checks.Checks) != 1 {
		t.Fatalf("checks = %+v, want one", checks.Checks)
	}
	if checks.Checks[0].State != "unknown" {
		t.Errorf("state = %q, want unknown before Phase 4", checks.Checks[0].State)
	}
	if len(checks.Checks[0].AgentIDs) != 1 || checks.Checks[0].AgentIDs[0] != agent.ID {
		t.Errorf("agent_ids = %v, want [%d]", checks.Checks[0].AgentIDs, agent.ID)
	}
}

// Duplicate agent names are a conflict, not a server error.
func TestDuplicateAgentName(t *testing.T) {
	h := newTestHandler(t)

	if rec := call(t, h, "POST", "/api/agents", "", map[string]string{"name": "home"}); rec.Code != http.StatusCreated {
		t.Fatalf("first create: code %d, body %s", rec.Code, rec.Body)
	}

	rec := call(t, h, "POST", "/api/agents", "", map[string]string{"name": "home"})
	if rec.Code != http.StatusConflict {
		t.Errorf("duplicate create: code %d, want %d", rec.Code, http.StatusConflict)
	}
}

// Bad check input is rejected with 400, not stored.
func TestCreateCheckValidation(t *testing.T) {
	h := newTestHandler(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{"missing name", map[string]any{"url": "http://example.com"}},
		{"bad url", map[string]any{"name": "x", "url": "example.com"}},
		{"wrong scheme", map[string]any{"name": "x", "url": "ftp://example.com"}},
		{"negative interval", map[string]any{"name": "x", "url": "http://example.com", "interval_seconds": -1}},
		{"bad status", map[string]any{"name": "x", "url": "http://example.com", "expected_status": 999}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(t, h, "POST", "/api/checks", "", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("code %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body)
			}
		})
	}
}

// Admin endpoints are closed without a session cookie.
func TestAdminEndpointsRequireSession(t *testing.T) {
	h := newTestHandler(t)

	requests := []struct {
		method string
		path   string
	}{
		{"GET", "/api/checks"},
		{"POST", "/api/checks"},
		{"GET", "/api/agents"},
		{"POST", "/api/agents"},
		{"DELETE", "/api/agents/1"},
	}

	for _, req := range requests {
		rec := callNoCookie(t, h, req.method, req.path, "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: code %d, want %d", req.method, req.path, rec.Code, http.StatusUnauthorized)
		}
	}
}

// A tampered cookie is as good as no cookie.
func TestTamperedSessionRejected(t *testing.T) {
	h := newTestHandler(t)

	admin := testAdmin()
	token, expiry := admin.NewSession(time.Now())
	cookie := admin.Cookie(token, expiry, false)
	cookie.Value += "x"

	req := httptest.NewRequest("GET", "/api/checks", nil)
	req.AddCookie(cookie)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("code %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// Agent endpoints still authenticate with the bearer key alone.
func TestAgentEndpointsIgnoreAdminSession(t *testing.T) {
	h := newTestHandler(t)

	rec := call(t, h, "POST", "/api/agents", "", map[string]string{"name": "home"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create agent: code %d, body %s", rec.Code, rec.Body)
	}
	var agent struct {
		Key string `json:"key"`
	}
	decode(t, rec, &agent)

	rec = callNoCookie(t, h, "GET", "/api/agent/checks", agent.Key, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("agent checks with key only: code %d, want 200", rec.Code)
	}

	rec = callNoCookie(t, h, "GET", "/api/agent/checks", "wrong", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("agent checks with wrong key: code %d, want 401", rec.Code)
	}
}
