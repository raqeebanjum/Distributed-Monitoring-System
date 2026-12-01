package checker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A matching status code is "ok" and there is no error text.
func TestCheckMatchingStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	got := New(2*time.Second).Check(context.Background(), srv.URL, http.StatusOK)

	if !got.OK {
		t.Errorf("OK = false, want true")
	}
	if got.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want %d", got.StatusCode, http.StatusOK)
	}
	if got.Error != "" {
		t.Errorf("Error = %q, want empty", got.Error)
	}
	if got.LatencyMS < 0 {
		t.Errorf("LatencyMS = %d, want >= 0", got.LatencyMS)
	}
}

// A non-matching status code is not ok, but it is not an error either:
// the server answered, it just answered with the wrong status.
func TestCheckWrongStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	got := New(2*time.Second).Check(context.Background(), srv.URL, http.StatusOK)

	if got.OK {
		t.Errorf("OK = true, want false")
	}
	if got.StatusCode != http.StatusNotFound {
		t.Errorf("StatusCode = %d, want %d", got.StatusCode, http.StatusNotFound)
	}
	if got.Error != "" {
		t.Errorf("Error = %q, want empty (a 404 is an answer, not a connection error)", got.Error)
	}
}

// A server that answers too slowly is reported as a timeout.
func TestCheckTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	got := New(50*time.Millisecond).Check(context.Background(), srv.URL, http.StatusOK)

	if got.OK {
		t.Errorf("OK = true, want false")
	}
	if got.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want 0 (no response)", got.StatusCode)
	}
	if got.Error != "timeout" {
		t.Errorf("Error = %q, want %q", got.Error, "timeout")
	}
}

// Nothing listening on the port: no response, and an error saying so.
func TestCheckUnreachableHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := srv.URL
	srv.Close() // stop it before we use the URL, so the connection is refused

	got := New(2*time.Second).Check(context.Background(), deadURL, http.StatusOK)

	if got.OK {
		t.Errorf("OK = true, want false")
	}
	if got.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want 0 (no response)", got.StatusCode)
	}
	if got.Error == "" {
		t.Errorf("Error is empty, want the connection error")
	}
}

// Exactly five redirects are followed; a sixth is refused.
func TestCheckFollowsFiveRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/5" {
			w.WriteHeader(http.StatusOK)
			return
		}
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if err != nil {
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("%s/%d", srv.URL, n+1), http.StatusFound)
	}))
	defer srv.Close()

	got := New(2*time.Second).Check(context.Background(), srv.URL+"/0", http.StatusOK)

	if !got.OK {
		t.Fatalf("OK = false (error %q), want true: five redirects should be allowed", got.Error)
	}
	if got.Error != "" {
		t.Errorf("Error = %q, want empty", got.Error)
	}
}

// A redirect chain that never ends is refused instead of looping forever.
func TestCheckTooManyRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()

	got := New(2*time.Second).Check(context.Background(), srv.URL, http.StatusOK)

	if got.OK {
		t.Errorf("OK = true, want false")
	}
	if !strings.Contains(got.Error, "too many redirects") {
		t.Errorf("Error = %q, want it to contain %q", got.Error, "too many redirects")
	}
}
