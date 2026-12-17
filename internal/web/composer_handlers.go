package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"nexus/internal/composer"
	"nexus/internal/workflows"
)

// FlowEditor is what the editable canvas needs from the composed-workflow
// set. *workflows.ComposedSet implements it.
type FlowEditor interface {
	Blocks() []composer.Spec
	Flows(ctx context.Context) ([]composer.Flow, error)
	Flow(ctx context.Context, id string) (composer.Flow, bool, error)
	Save(ctx context.Context, f composer.Flow) (workflows.SaveResult, error)
	Delete(ctx context.Context, id string) error
	Validate(f composer.Flow) []string
	Preview(f composer.Flow, payload string) (workflows.Preview, error)
	Workflows() []workflows.Workflow
	IsLive(id string) bool
}

// WithComposer enables the flow editor and makes composed workflows visible
// everywhere the built-in ones are. Call it before serving.
func (s *Server) WithComposer(e FlowEditor) *Server {
	s.composer = e
	s.mux.HandleFunc("GET /composer", s.handleComposerPage)
	s.mux.HandleFunc("GET /composer/{id}", s.handleComposerPage)
	s.mux.HandleFunc("POST /composer/api/validate", s.handleComposerValidate)
	s.mux.HandleFunc("PUT /composer/api/flows", s.handleComposerSave)
	s.mux.HandleFunc("DELETE /composer/api/flows/{id}", s.handleComposerDelete)
	s.mux.HandleFunc("POST /composer/api/preview", s.handleComposerPreview)
	return s
}

// allWorkflows is the built-in workflows followed by the live composed ones.
func (s *Server) allWorkflows() []workflows.Workflow {
	if s.composer == nil {
		return s.workflows
	}
	return append(append([]workflows.Workflow{}, s.workflows...), s.composer.Workflows()...)
}

type composerPageView struct {
	FlowJSON   string // the flow being edited, or "" for a new one
	BlocksJSON string
	Flows      []composerListItem
	ActiveID   string
	Live       bool
	NotFound   bool
}

type composerListItem struct {
	ID, Name string
	Live     bool
	Active   bool
}

func (s *Server) handleComposerPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	view := composerPageView{ActiveID: r.PathValue("id")}

	blocks, _ := json.Marshal(s.composer.Blocks())
	view.BlocksJSON = string(blocks)

	flows, err := s.composer.Flows(ctx)
	if err != nil {
		s.logger.Error("list flows failed", "error", err)
	}
	for _, f := range flows {
		view.Flows = append(view.Flows, composerListItem{ID: f.ID, Name: f.Name, Live: s.composer.IsLive(f.ID), Active: f.ID == view.ActiveID})
	}

	if view.ActiveID != "" {
		f, ok, err := s.composer.Flow(ctx, view.ActiveID)
		if err != nil {
			s.logger.Error("get flow failed", "flow", view.ActiveID, "error", err)
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			view.NotFound = true
			s.render(w, "composer.html", view)
			return
		}
		doc, _ := json.Marshal(f)
		view.FlowJSON = string(doc)
		view.Live = s.composer.IsLive(f.ID)
	}
	s.render(w, "composer.html", view)
}

// decodeJSON reads a size-limited JSON body. Requiring a JSON content type
// keeps cross-site form posts from reaching these state-changing endpoints.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "content type must be application/json"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON: " + err.Error()})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleComposerValidate(w http.ResponseWriter, r *http.Request) {
	var f composer.Flow
	if !decodeJSON(w, r, &f) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"problems": nonNil(s.composer.Validate(f))})
}

func (s *Server) handleComposerSave(w http.ResponseWriter, r *http.Request) {
	var f composer.Flow
	if !decodeJSON(w, r, &f) {
		return
	}
	res, err := s.composer.Save(r.Context(), f)
	if err != nil {
		s.logger.Error("save flow failed", "flow", f.ID, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not save flow"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved": res.Saved, "live": res.Live, "problems": nonNil(res.Problems), "url": "/composer/" + url.PathEscape(f.ID),
	})
}

func (s *Server) handleComposerDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.composer.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.logger.Error("delete flow failed", "flow", r.PathValue("id"), "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "could not delete flow"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleComposerPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Flow    composer.Flow `json:"flow"`
		Payload string        `json:"payload"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.composer.Preview(req.Flow, req.Payload)
	if err != nil {
		var ve *composer.ValidationError
		if errors.As(err, &ve) {
			writeJSON(w, http.StatusOK, map[string]any{"problems": ve.Problems})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"canonical": p.CanonicalJSON, "target": p.TargetJSON, "key": p.IdempotencyKey})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
