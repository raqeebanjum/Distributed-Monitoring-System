package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCheckPassword(t *testing.T) {
	a := NewAdmin("admin", "secret-pass", testSecret)

	if !a.CheckPassword("admin", "secret-pass") {
		t.Error("correct credentials rejected")
	}

	bad := []struct {
		user string
		pass string
	}{
		{"admin", "wrong"},
		{"other", "secret-pass"},
		{"", ""},
	}
	for _, tc := range bad {
		if a.CheckPassword(tc.user, tc.pass) {
			t.Errorf("CheckPassword(%q, %q) = true, want false", tc.user, tc.pass)
		}
	}
}

func TestAdminSessionRoundTrip(t *testing.T) {
	a := NewAdmin("admin", "pw", testSecret)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	token, expiry := a.NewSession(now)
	if !expiry.Equal(now.Add(SessionLifetime)) {
		t.Errorf("expiry = %v, want %v", expiry, now.Add(SessionLifetime))
	}

	session, ok := a.VerifySession(token, now)
	if !ok || session.Username != "admin" {
		t.Fatalf("VerifySession = %+v, %v; want the admin session", session, ok)
	}

	// A validly signed token for a different username must still be rejected.
	other := NewAdmin("other", "pw", testSecret)
	otherToken, _ := other.NewSession(now)
	if _, ok := a.VerifySession(otherToken, now); ok {
		t.Error("session for another user was accepted")
	}

	if _, ok := a.VerifySession(token+"x", now); ok {
		t.Error("tampered token was accepted")
	}
}

func TestCookieFlags(t *testing.T) {
	a := NewAdmin("admin", "pw", testSecret)
	now := time.Now()
	token, expiry := a.NewSession(now)

	c := a.Cookie(token, expiry, true)
	if !c.HttpOnly || c.Path != "/" || c.SameSite != http.SameSiteLaxMode || !c.Secure {
		t.Errorf("cookie flags = %+v, want HttpOnly, Path=/, SameSite=Lax, Secure", c)
	}
	if c.MaxAge != 24*60*60 {
		t.Errorf("MaxAge = %d, want 86400", c.MaxAge)
	}

	if a.Cookie(token, expiry, false).Secure {
		t.Error("Secure is set while COOKIE_SECURE is false")
	}

	expired := a.ExpiredCookie(false)
	if expired.MaxAge != -1 || expired.Value != "" {
		t.Errorf("expired cookie = %+v, want empty value and MaxAge -1", expired)
	}
}

func TestRequireAPI(t *testing.T) {
	a := NewAdmin("admin", "pw", testSecret)
	token, expiry := a.NewSession(time.Now())

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := a.RequireAPI(next)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/checks", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without cookie: status = %d, want 401", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/checks", nil)
	req.AddCookie(a.Cookie(token, expiry, false))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("with cookie: status = %d, want 204", rec.Code)
	}
}

func TestRequirePage(t *testing.T) {
	a := NewAdmin("admin", "pw", testSecret)
	token, expiry := a.NewSession(time.Now())

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := a.RequirePage(next)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/checks", nil))
	if rec.Code != http.StatusSeeOther {
		t.Errorf("without cookie: status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want /login", loc)
	}

	req := httptest.NewRequest(http.MethodGet, "/checks", nil)
	req.AddCookie(a.Cookie(token, expiry, false))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("with cookie: status = %d, want 204", rec.Code)
	}
}
