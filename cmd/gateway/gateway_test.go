package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testGateway(t *testing.T, upstream string, general, login int, trust bool) *Gateway {
	t.Helper()

	g, err := New(upstream, general, login, trust, testLogger())
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}

	return g
}

func newUpstream(t *testing.T) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	return srv
}

type requestOptions struct {
	remoteAddr string
	withAuth   bool
	withCookie bool
	xff        string
	accept     string
}

func doRequest(g *Gateway, method, path string, opts requestOptions) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if opts.remoteAddr != "" {
		req.RemoteAddr = opts.remoteAddr
	}
	if opts.withAuth {
		req.Header.Set("Authorization", "Bearer test-key")
	}
	if opts.withCookie {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "anything"})
	}
	if opts.xff != "" {
		req.Header.Set("X-Forwarded-For", opts.xff)
	}
	if opts.accept != "" {
		req.Header.Set("Accept", opts.accept)
	}

	rec := httptest.NewRecorder()
	g.Handler().ServeHTTP(rec, req)

	return rec
}

func TestProxyForwardsRequestAndResponse(t *testing.T) {
	type observed struct {
		method string
		path   string
	}
	seen := make(chan observed, 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- observed{method: r.Method, path: r.URL.Path}
		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, "hello")
	}))
	defer upstream.Close()

	g := testGateway(t, upstream.URL, 1000, 5, false)
	rec := doRequest(g, http.MethodPost, "/checks", requestOptions{withCookie: true})

	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if rec.Body.String() != "hello" {
		t.Errorf("body = %q, want hello", rec.Body.String())
	}

	got := <-seen
	if got.method != http.MethodPost || got.path != "/checks" {
		t.Errorf("upstream saw %s %s, want POST /checks", got.method, got.path)
	}

	if rec.Header().Get("X-Upstream") != "yes" {
		t.Error("upstream response header was not passed through")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("security headers are missing")
	}
}

func TestPrecheck(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 1000, 5, false)

	tests := []struct {
		name   string
		method string
		path   string
		opts   requestOptions
		want   int
	}{
		{"no credentials", "GET", "/checks", requestOptions{}, http.StatusUnauthorized},
		{"authorization header", "GET", "/api/agent/checks", requestOptions{withAuth: true}, http.StatusNoContent},
		{"session cookie", "GET", "/checks", requestOptions{withCookie: true}, http.StatusNoContent},
		{"login page", "GET", "/login", requestOptions{}, http.StatusNoContent},
		{"login submit", "POST", "/login", requestOptions{}, http.StatusNoContent},
		{"static asset", "GET", "/static/app.css", requestOptions{}, http.StatusNoContent},
		{"favicon", "GET", "/favicon.ico", requestOptions{}, http.StatusNoContent},
		{"other POST without credentials", "POST", "/checks", requestOptions{}, http.StatusUnauthorized},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(g, tc.method, tc.path, tc.opts)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestBrowserNavigationRedirectsToLogin(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 1000, 5, false)

	rec := doRequest(g, http.MethodGet, "/checks", requestOptions{accept: "text/html,application/xhtml+xml"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want /login", loc)
	}

	// The same request without a browser Accept header is an API call.
	rec = doRequest(g, http.MethodGet, "/api/checks", requestOptions{})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("API status = %d, want 401", rec.Code)
	}
}

func TestSecurityHeadersOnRejection(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 1000, 5, false)

	rec := doRequest(g, http.MethodGet, "/", requestOptions{})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}

	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestGeneralRateLimit(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 3, 1000, false)

	for i := 0; i < 3; i++ {
		if rec := doRequest(g, http.MethodGet, "/", requestOptions{withCookie: true}); rec.Code != http.StatusNoContent {
			t.Fatalf("request %d: status = %d, want %d", i+1, rec.Code, http.StatusNoContent)
		}
	}

	if rec := doRequest(g, http.MethodGet, "/", requestOptions{withCookie: true}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("over the limit: status = %d, want 429", rec.Code)
	}
}

func TestLoginRateLimitIsStricter(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 1000, 2, false)

	for i := 0; i < 2; i++ {
		if rec := doRequest(g, http.MethodPost, "/login", requestOptions{}); rec.Code != http.StatusNoContent {
			t.Fatalf("login %d: status = %d, want %d", i+1, rec.Code, http.StatusNoContent)
		}
	}

	if rec := doRequest(g, http.MethodPost, "/login", requestOptions{}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("third login: status = %d, want 429", rec.Code)
	}

	// Only POST /login uses the strict bucket.
	if rec := doRequest(g, http.MethodGet, "/login", requestOptions{}); rec.Code != http.StatusNoContent {
		t.Errorf("GET /login after limit: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

func TestRateLimitPerIP(t *testing.T) {
	upstream := newUpstream(t)
	g := testGateway(t, upstream.URL, 1, 1000, false)

	a := requestOptions{remoteAddr: "10.0.0.1:1111", withCookie: true}
	b := requestOptions{remoteAddr: "10.0.0.2:1111", withCookie: true}

	if rec := doRequest(g, http.MethodGet, "/", a); rec.Code != http.StatusNoContent {
		t.Fatalf("first request from A: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if rec := doRequest(g, http.MethodGet, "/", a); rec.Code != http.StatusTooManyRequests {
		t.Errorf("second request from A: status = %d, want 429", rec.Code)
	}
	if rec := doRequest(g, http.MethodGet, "/", b); rec.Code != http.StatusNoContent {
		t.Errorf("first request from B: status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name       string
		trustProxy bool
		remoteAddr string
		xff        string
		want       string
	}{
		{"connection only", false, "1.2.3.4:5678", "", "1.2.3.4"},
		{"ignore xff", false, "1.2.3.4:5678", "9.9.9.9", "1.2.3.4"},
		{"trust xff", true, "10.0.0.1:5678", "9.9.9.9, 10.0.0.2", "9.9.9.9"},
		{"trusted without xff", true, "10.0.0.1:5678", "", "10.0.0.1"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}

			if got := clientIP(req, tc.trustProxy); got != tc.want {
				t.Errorf("clientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEvictIdleLimiters(t *testing.T) {
	l := newIPLimiters(60)
	t0 := time.Unix(1000, 0)

	l.allow("old", t0)
	l.allow("new", t0.Add(time.Hour))

	l.evictIdle(t0.Add(30 * time.Minute))

	if _, ok := l.limiters["old"]; ok {
		t.Error("idle limiter was not evicted")
	}
	if _, ok := l.limiters["new"]; !ok {
		t.Error("active limiter was evicted")
	}
}

func TestProxyErrorReturnsBadGateway(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := dead.URL
	dead.Close()

	g := testGateway(t, url, 100, 5, false)
	rec := doRequest(g, http.MethodGet, "/", requestOptions{withCookie: true})

	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

func TestNewRejectsBadConfiguration(t *testing.T) {
	if _, err := New("not a url", 10, 5, false, testLogger()); err == nil {
		t.Error("relative upstream URL was accepted")
	}
	if _, err := New("http://127.0.0.1:1", 0, 5, false, testLogger()); err == nil {
		t.Error("zero rate limit was accepted")
	}
}
