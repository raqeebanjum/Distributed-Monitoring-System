package notifier

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNotifyPostsDiscordPayload(t *testing.T) {
	type received struct {
		method      string
		contentType string
		content     string
	}
	requests := make(chan received, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}

		requests <- received{
			method:      r.Method,
			contentType: r.Header.Get("Content-Type"),
			content:     body.Content,
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	n := New(srv.URL, testLogger())
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	n.Notify("example.com", "down", at)
	n.Wait()

	select {
	case got := <-requests:
		if got.method != http.MethodPost {
			t.Errorf("method = %q, want POST", got.method)
		}
		if got.contentType != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got.contentType)
		}
		for _, want := range []string{"example.com", "down", "2026-01-01T12:00:00Z"} {
			if !strings.Contains(got.content, want) {
				t.Errorf("content %q is missing %q", got.content, want)
			}
		}
	default:
		t.Fatal("no webhook request was made")
	}
}

func TestNotifyWithoutURLDoesNothing(t *testing.T) {
	n := New("", testLogger())
	if n.Enabled() {
		t.Error("Enabled() = true for an empty URL")
	}

	n.Notify("example.com", "down", time.Now())
	n.Wait() // must return immediately and not panic
}

func TestNotifyToleratesFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()

	n := New(srv.URL, testLogger())
	n.Notify("example.com", "down", time.Now())
	n.Wait() // the error is logged, not returned to the caller
}
