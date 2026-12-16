// Package web is a thin, server-rendered observability and manual-testing
// UI for the sync workflows. It reads workflow/cursor state and run history
// and exposes a handful of safe manual actions (poll now, reset cursor,
// replay a record, preview a mapping) — it does not let you author
// workflows or mappings; those stay in Go code.
package web

import (
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net/http"

	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/workflows"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static/*.css
var staticFS embed.FS

// HealthChecker is the slice of the Mock CRM connector the dashboard uses
// for its connector-health card.
type HealthChecker interface {
	Health(ctx context.Context) error
}

// DataResetter wipes all persisted Nexus state (cursors, ledger, runs).
type DataResetter interface {
	Reset(ctx context.Context) error
}

// Server serves the observability UI. It holds only the dependencies the
// handlers need, injected explicitly rather than read from globals.
type Server struct {
	mux       *http.ServeMux
	logger    *slog.Logger
	workflows []workflows.Workflow
	cursors   platform.CursorStore
	autoPoll  platform.AutoPollStore
	runsStore runs.Store
	resetter  DataResetter
	templates *template.Template

	mockcrm       HealthChecker
	mockcrmURL    string
	salesforceTgt string // base URL, or a note that the offline fixture is in use
	erpTgt        string // base URL, or a note that the offline fixture is in use
}

func NewServer(logger *slog.Logger, wfs []workflows.Workflow, cursors platform.CursorStore, autoPoll platform.AutoPollStore, runsStore runs.Store, resetter DataResetter, mockcrm HealthChecker, mockcrmURL, salesforceTarget, erpTarget string) *Server {
	s := &Server{
		mux:           http.NewServeMux(),
		logger:        logger,
		workflows:     wfs,
		cursors:       cursors,
		autoPoll:      autoPoll,
		runsStore:     runsStore,
		resetter:      resetter,
		templates:     template.Must(template.New("").Funcs(templateFuncs).ParseFS(templatesFS, "templates/*.html")),
		mockcrm:       mockcrm,
		mockcrmURL:    mockcrmURL,
		salesforceTgt: salesforceTarget,
		erpTgt:        erpTarget,
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

// workflow looks up a registered workflow by ID.
func (s *Server) workflow(id string) (workflows.Workflow, bool) {
	for _, w := range s.workflows {
		if w.ID() == id {
			return w, true
		}
	}
	return nil, false
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleDashboard)
	s.mux.HandleFunc("GET /workflows", s.handleWorkflowsList)
	s.mux.HandleFunc("GET /workflows/{id}", s.handleWorkflowDetail)
	s.mux.HandleFunc("POST /workflows/{id}/poll", s.handlePoll)
	s.mux.HandleFunc("POST /workflows/{id}/auto-poll", s.handleSetAutoPoll)
	s.mux.HandleFunc("POST /workflows/{id}/reset-cursor", s.handleResetCursor)

	s.mux.HandleFunc("POST /admin/reset-db", s.handleResetDB)

	s.mux.HandleFunc("GET /runs", s.handleRunsList)
	s.mux.HandleFunc("GET /runs/{id}", s.handleRunDetail)
	s.mux.HandleFunc("POST /runs/{id}/replay", s.handleReplay)

	s.mux.HandleFunc("GET /mapping", s.handleMappingForm)
	s.mux.HandleFunc("POST /mapping/preview", s.handleMappingPreview)

	s.mux.Handle("GET /static/", http.FileServerFS(staticFS))
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.templates.ExecuteTemplate(w, name, data); err != nil {
		s.logger.Error("render template failed", "template", name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
