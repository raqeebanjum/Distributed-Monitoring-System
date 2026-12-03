// Command gateway is the only publicly exposed process. It applies security
// headers, rate limits, a cheap credential precheck, request logging, and
// proxies everything to the server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
)

// limiterIdle is how long an unused per-IP limiter is kept before cleanup.
const limiterIdle = 10 * time.Minute

// Gateway is the public reverse proxy in front of the server.
type Gateway struct {
	proxy      *httputil.ReverseProxy
	general    *ipLimiters
	login      *ipLimiters
	trustProxy bool
	log        *slog.Logger
}

// New builds the gateway. Both limits are requests per minute, per client IP.
func New(upstreamURL string, ratePerMinute, loginPerMinute int, trustProxy bool, log *slog.Logger) (*Gateway, error) {
	target, err := url.Parse(upstreamURL)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("UPSTREAM_URL must be an absolute URL, got %q", upstreamURL)
	}
	if ratePerMinute < 1 || loginPerMinute < 1 {
		return nil, fmt.Errorf("rate limits must be at least 1 request per minute")
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Error("proxy request failed", "path", r.URL.Path, "err", err)
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}

	return &Gateway{
		proxy:      proxy,
		general:    newIPLimiters(ratePerMinute),
		login:      newIPLimiters(loginPerMinute),
		trustProxy: trustProxy,
		log:        log,
	}, nil
}

// Handler wraps the proxy with headers, limits, the precheck and logging.
func (g *Gateway) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		setSecurityHeaders(rec)

		ip := clientIP(r, g.trustProxy)

		switch {
		case !g.allowed(ip, r, start):
			http.Error(rec, "too many requests", http.StatusTooManyRequests)
		case !hasCredentials(r) && !precheckExempt(r):
			// Browsers navigating to a page are sent to the login form; API
			// clients and agents get the 401 the brief asks for.
			if r.Method == http.MethodGet && wantsHTML(r) {
				http.Redirect(rec, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(rec, "unauthorized", http.StatusUnauthorized)
			}
		default:
			g.proxy.ServeHTTP(rec, r)
		}

		g.log.Info("request",
			"method", r.Method,
			"path", r.URL.RequestURI(),
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"ip", ip)
	})
}

// allowed takes a token from the general bucket and, for POST /login, from the
// much stricter login bucket as well.
func (g *Gateway) allowed(ip string, r *http.Request, now time.Time) bool {
	if !g.general.allow(ip, now) {
		return false
	}

	if r.Method == http.MethodPost && r.URL.Path == "/login" {
		return g.login.allow(ip, now)
	}

	return true
}

// CleanupLoop evicts idle per-IP limiters until ctx is cancelled.
func (g *Gateway) CleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			cutoff := now.Add(-limiterIdle)
			g.general.evictIdle(cutoff)
			g.login.evictIdle(cutoff)
		}
	}
}

// wantsHTML reports whether this is a browser navigation rather than an API
// call. It is only used to choose between a redirect and a 401.
func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// hasCredentials is only a cheap check; the server does the real validation.
func hasCredentials(r *http.Request) bool {
	if r.Header.Get("Authorization") != "" {
		return true
	}
	if _, err := r.Cookie(auth.SessionCookieName); err == nil {
		return true
	}

	return false
}

// precheckExempt lists the only requests that need no credentials.
func precheckExempt(r *http.Request) bool {
	switch r.URL.Path {
	case "/login":
		return r.Method == http.MethodGet || r.Method == http.MethodPost
	case "/favicon.ico", "/robots.txt":
		return true
	}

	return strings.HasPrefix(r.URL.Path, "/static/")
}

// clientIP is the address used for rate limiting. X-Forwarded-For is trusted
// only when TRUST_PROXY=true, because anyone can send that header.
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			if ip := strings.TrimSpace(first); ip != "" {
				return ip
			}
		}
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	return host
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

// statusRecorder remembers the status code so the log line can include it.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.wroteHeader {
		return
	}
	s.wroteHeader = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the real writer, and Flush keeps
// streaming responses working through the wrapper.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
