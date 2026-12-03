// Package web renders the HTML pages with html/template. There is no login
// yet; every page is open on the local machine.
package web

import (
	"bytes"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/auth"
	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
	webtemplates "github.com/raqeebanjum/distributed-monitoring-system/web"
)

// Server renders the dashboard, checks and agents pages.
type Server struct {
	store        *store.Store
	publicURL    string
	admin        *auth.Admin
	cookieSecure bool
	pages        map[string]*template.Template
	partials     *template.Template
}

// New parses the embedded templates. base.html is parsed together with each
// page, because every page defines its own "content" block.
func New(st *store.Store, publicURL string, admin *auth.Admin, cookieSecure bool) (*Server, error) {
	funcs := template.FuncMap{"humanTime": humanTime}

	pages := make(map[string]*template.Template, 4)
	for _, page := range []string{"dashboard", "checks", "agents", "login"} {
		t, err := template.New("base").Funcs(funcs).ParseFS(
			webtemplates.Templates,
			"templates/base.html",
			"templates/"+page+".html",
			"templates/partials/*.html",
		)
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		pages[page] = t
	}

	partials, err := template.New("partials").Funcs(funcs).ParseFS(
		webtemplates.Templates,
		"templates/partials/*.html",
	)
	if err != nil {
		return nil, fmt.Errorf("parse partials: %w", err)
	}

	return &Server{
		store:        st,
		publicURL:    strings.TrimRight(publicURL, "/"),
		admin:        admin,
		cookieSecure: cookieSecure,
		pages:        pages,
		partials:     partials,
	}, nil
}

// Handler builds the page router. Login and logout are public; every other
// page and action requires a valid session cookie.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)

	mux.Handle("GET /{$}", s.requireLogin(s.handleDashboard))
	mux.Handle("GET /checks", s.requireLogin(s.handleChecks))
	mux.Handle("POST /checks", s.requireLogin(s.handleCreateCheck))
	mux.Handle("POST /checks/{id}", s.requireLogin(s.handleUpdateCheck))
	mux.Handle("POST /checks/{id}/delete", s.requireLogin(s.handleDeleteCheck))

	mux.Handle("GET /agents", s.requireLogin(s.handleAgents))
	mux.Handle("POST /agents", s.requireLogin(s.handleCreateAgent))
	mux.Handle("POST /agents/{id}/delete", s.requireLogin(s.handleDeleteAgent))

	mux.Handle("GET /partials/dashboard-table", s.requireLogin(s.handleDashboardTable))

	return mux
}

// requireLogin wraps one page handler with the session check.
func (s *Server) requireLogin(h http.HandlerFunc) http.Handler {
	return s.admin.RequirePage(h)
}

// render executes a whole page into a buffer first, so a template error still
// produces a clean 500 instead of half a page.
func (s *Server) render(w http.ResponseWriter, status int, page string, data any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}

	s.execute(w, status, t, "base", data)
}

func (s *Server) renderPartial(w http.ResponseWriter, status int, name string, data any) {
	s.execute(w, status, s.partials, name, data)
}

func (s *Server) execute(w http.ResponseWriter, status int, t *template.Template, name string, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		slog.Error("render template", "template", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Error("write response", "err", err)
	}
}

// humanTime turns an RFC 3339 timestamp into readable local time.
func humanTime(value string) string {
	if value == "" {
		return "never"
	}

	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}

	return t.Local().Format("Jan 2 15:04:05")
}
