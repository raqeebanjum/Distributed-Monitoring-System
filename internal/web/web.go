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

	"github.com/raqeebanjum/distributed-monitoring-system/internal/store"
	webtemplates "github.com/raqeebanjum/distributed-monitoring-system/web"
)

// Server renders the dashboard, checks and agents pages.
type Server struct {
	store     *store.Store
	publicURL string
	pages     map[string]*template.Template
	partials  *template.Template
}

// New parses the embedded templates. base.html is parsed together with each
// page, because every page defines its own "content" block.
func New(st *store.Store, publicURL string) (*Server, error) {
	funcs := template.FuncMap{"humanTime": humanTime}

	pages := make(map[string]*template.Template, 3)
	for _, page := range []string{"dashboard", "checks", "agents"} {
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
		store:     st,
		publicURL: strings.TrimRight(publicURL, "/"),
		pages:     pages,
		partials:  partials,
	}, nil
}

// Handler builds the page router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", s.handleDashboard)
	mux.HandleFunc("GET /checks", s.handleChecks)
	mux.HandleFunc("POST /checks", s.handleCreateCheck)
	mux.HandleFunc("POST /checks/{id}", s.handleUpdateCheck)
	mux.HandleFunc("POST /checks/{id}/delete", s.handleDeleteCheck)

	mux.HandleFunc("GET /agents", s.handleAgents)
	mux.HandleFunc("POST /agents", s.handleCreateAgent)
	mux.HandleFunc("POST /agents/{id}/delete", s.handleDeleteAgent)

	// htmx asks for this every five seconds to refresh the dashboard table.
	mux.HandleFunc("GET /partials/dashboard-table", s.handleDashboardTable)

	return mux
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
