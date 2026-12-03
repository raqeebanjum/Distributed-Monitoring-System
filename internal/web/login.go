package web

import (
	"log/slog"
	"net/http"
	"time"
)

type loginPage struct {
	Title    string
	Nav      string
	Error    string
	Username string
}

// GET /login
func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	// Someone who is already signed in does not need the form.
	if _, ok := s.admin.FromRequest(r, time.Now()); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	s.render(w, http.StatusOK, "login", loginPage{Title: "Login", Nav: "login"})
}

// POST /login
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.render(w, http.StatusBadRequest, "login", loginPage{
			Title: "Login",
			Nav:   "login",
			Error: "Could not read the form.",
		})
		return
	}

	username := r.PostForm.Get("username")
	password := r.PostForm.Get("password")

	if !s.admin.CheckPassword(username, password) {
		slog.Warn("failed admin login", "username", username, "remote", r.RemoteAddr)
		s.render(w, http.StatusUnauthorized, "login", loginPage{
			Title:    "Login",
			Nav:      "login",
			Error:    "Wrong username or password.",
			Username: username,
		})
		return
	}

	token, expiry := s.admin.NewSession(time.Now())
	http.SetCookie(w, s.admin.Cookie(token, expiry, s.cookieSecure))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// POST /logout
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, s.admin.ExpiredCookie(s.cookieSecure))
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
