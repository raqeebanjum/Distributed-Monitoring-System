package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/model"
)

// testLogger throws log output away so tests stay quiet.
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestFetchChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/checks" {
			t.Errorf("path = %q, want /api/agent/checks", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want Bearer test-key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"checks":[{"id":7,"name":"x","url":"http://example.com","interval_seconds":60,"timeout_seconds":10,"expected_status":200}]}`)
	}))
	defer srv.Close()

	a := newAgent(srv.URL, "test-key", time.Second, testLogger())

	checks, err := a.fetchChecks(context.Background())
	if err != nil {
		t.Fatalf("fetchChecks: %v", err)
	}
	if len(checks) != 1 || checks[0].ID != 7 {
		t.Errorf("checks = %+v, want one check with id 7", checks)
	}
}

func TestFetchChecksRejectsWrongKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"unknown agent key"}`)
	}))
	defer srv.Close()

	a := newAgent(srv.URL, "wrong", time.Second, testLogger())

	_, err := a.fetchChecks(context.Background())
	if err == nil {
		t.Fatal("fetchChecks succeeded, want error")
	}
	if !strings.Contains(err.Error(), "unknown agent key") {
		t.Errorf("error = %q, want it to contain the server message", err)
	}
}

func TestPostResult(t *testing.T) {
	results := make(chan model.Result, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/results" {
			t.Errorf("path = %q, want /api/agent/results", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want Bearer test-key", got)
		}
		var result model.Result
		if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
			t.Errorf("decode body: %v", err)
		}
		results <- result
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	a := newAgent(srv.URL, "test-key", time.Second, testLogger())

	want := model.Result{
		CheckID:    7,
		CheckedAt:  "2026-01-01T12:00:00Z",
		OK:         true,
		StatusCode: 200,
		LatencyMS:  12,
	}
	if err := a.postResult(context.Background(), want); err != nil {
		t.Fatalf("postResult: %v", err)
	}

	got := <-results
	if got != want {
		t.Errorf("posted result = %+v, want %+v", got, want)
	}
}

func TestHeartbeatSendsVersion(t *testing.T) {
	versions := make(chan string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/heartbeat" {
			t.Errorf("path = %q, want /api/agent/heartbeat", r.URL.Path)
		}
		var body struct {
			AgentVersion string `json:"agent_version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		versions <- body.AgentVersion
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	a := newAgent(srv.URL, "test-key", time.Second, testLogger())

	if err := a.heartbeat(context.Background()); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}

	if got := <-versions; got != version {
		t.Errorf("agent_version = %q, want %q", got, version)
	}
}
