package auth

import (
	"crypto/subtle"
	"io"
	"net/http"
	"time"
)

// SessionCookieName is the name of the admin session cookie.
const SessionCookieName = "session"

// SessionLifetime is how long one login lasts.
const SessionLifetime = 24 * time.Hour

// Admin holds the single admin account and issues its sessions.
type Admin struct {
	user     string
	password string
	signer   *Signer
}

// NewAdmin returns the admin account built from the environment.
func NewAdmin(user, password, secret string) *Admin {
	return &Admin{user: user, password: password, signer: NewSigner(secret)}
}

// CheckPassword compares both fields in constant time.
func (a *Admin) CheckPassword(user, password string) bool {
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(a.user)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(a.password)) == 1

	return userOK && passOK
}

// NewSession returns a signed cookie value and its expiry.
func (a *Admin) NewSession(now time.Time) (string, time.Time) {
	expiry := now.Add(SessionLifetime)
	return a.signer.Sign(a.user, expiry), expiry
}

// VerifySession accepts a cookie value only if it is correctly signed, not
// expired, and belongs to the configured admin.
func (a *Admin) VerifySession(value string, now time.Time) (Session, bool) {
	session, ok := a.signer.Verify(value, now)
	if !ok || session.Username != a.user {
		return Session{}, false
	}

	return session, true
}

// FromRequest reads and verifies the session cookie on a request.
func (a *Admin) FromRequest(r *http.Request, now time.Time) (Session, bool) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return Session{}, false
	}

	return a.VerifySession(cookie.Value, now)
}

// Cookie builds the Set-Cookie value for a new session. secure is true when
// the dashboard is served over HTTPS (COOKIE_SECURE=true).
func (a *Admin) Cookie(value string, expiry time.Time, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  expiry,
		MaxAge:   int(SessionLifetime.Seconds()),
	}
}

// ExpiredCookie builds the Set-Cookie that clears the session.
func (a *Admin) ExpiredCookie(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	}
}

// RequirePage wraps a page handler. A request without a valid session is sent
// to the login page.
func (a *Admin) RequirePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.FromRequest(r, time.Now()); !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequireAPI wraps an admin JSON handler. A request without a valid session
// gets 401 with the usual error shape.
func (a *Admin) RequireAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.FromRequest(r, time.Now()); !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"authentication required"}`+"\n")
			return
		}

		next.ServeHTTP(w, r)
	})
}
