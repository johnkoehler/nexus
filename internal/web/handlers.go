package web

import (
	"net/http"
	"net/url"
	"time"

	"nexus/internal/runs"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	all, err := s.runsStore.List(ctx)
	if err != nil {
		s.logger.Error("list runs failed", "error", err)
	}

	view := dashboardView{
		MockCRMURL:    s.mockcrmURL,
		SalesforceTgt: s.salesforceTgt,
		PollError:     r.URL.Query().Get("poll_error"),
	}
	if err := s.mockcrm.Health(ctx); err != nil {
		view.MockCRMHealth = "unreachable: " + err.Error()
	} else {
		view.MockCRMHealth = "ok"
	}

	for _, wf := range s.workflows {
		cursor, err := s.cursors.Get(ctx, wf.CursorKey())
		if err != nil {
			s.logger.Error("load cursor failed", "workflow", wf.ID(), "error", err)
		}
		view.Workflows = append(view.Workflows, workflowView{ID: wf.ID(), Schema: wf.Schema(), Cursor: cursor})
	}

	for _, rec := range all {
		switch rec.Status {
		case runs.StatusSynced:
			view.SyncedCount++
		case runs.StatusSkippedIdempotent:
			view.SkippedCount++
		case runs.StatusValidationFailed, runs.StatusTargetError:
			view.ErrorCount++
		}
	}
	if len(all) > 10 {
		all = all[:10]
	}
	view.RecentRuns = all

	s.render(w, "dashboard.html", view)
}

func (s *Server) handlePoll(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflow(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := wf.Run(r.Context()); err != nil {
		s.logger.Error("manual poll failed", "workflow", wf.ID(), "error", err)
		http.Redirect(w, r, "/?poll_error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleResetCursor(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflow(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.cursors.Set(r.Context(), wf.CursorKey(), time.Time{}); err != nil {
		s.logger.Error("reset cursor failed", "workflow", wf.ID(), "error", err)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleResetDB(w http.ResponseWriter, r *http.Request) {
	if err := s.resetter.Reset(r.Context()); err != nil {
		s.logger.Error("reset db failed", "error", err)
		http.Redirect(w, r, "/?poll_error="+url.QueryEscape("reset db: "+err.Error()), http.StatusSeeOther)
		return
	}
	s.logger.Info("nexus db reset: cursors, idempotency ledger and run history cleared")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleRunsList(w http.ResponseWriter, r *http.Request) {
	list, err := s.runsStore.List(r.Context())
	if err != nil {
		s.logger.Error("list runs failed", "error", err)
	}
	s.render(w, "runs.html", runsListView{Runs: list})
}

func (s *Server) handleRunDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok, err := s.runsStore.Get(r.Context(), id)
	if err != nil {
		s.logger.Error("get run failed", "id", id, "error", err)
	}
	s.render(w, "run_detail.html", runDetailView{Record: rec, NotFound: !ok})
}

func (s *Server) handleReplay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")

	rec, ok, err := s.runsStore.Get(ctx, id)
	if err != nil || !ok {
		if err != nil {
			s.logger.Error("get run for replay failed", "id", id, "error", err)
		}
		http.Redirect(w, r, "/runs", http.StatusSeeOther)
		return
	}

	wf, ok := s.workflow(rec.WorkflowID)
	if !ok {
		s.logger.Error("replay: workflow no longer registered", "id", id, "workflow", rec.WorkflowID)
		http.Redirect(w, r, "/runs/"+id, http.StatusSeeOther)
		return
	}

	replayed, err := wf.ReplayJSON(ctx, rec.SourcePayload)
	if err != nil {
		s.logger.Error("replay failed", "id", id, "error", err)
		http.Redirect(w, r, "/runs/"+id, http.StatusSeeOther)
		return
	}
	saved, err := s.runsStore.Append(ctx, replayed)
	if err != nil {
		s.logger.Error("persist replay result failed", "id", id, "error", err)
		http.Redirect(w, r, "/runs/"+id, http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/runs/"+saved.ID, http.StatusSeeOther)
}

func (s *Server) handleMappingForm(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("workflow")
	wf, ok := s.workflow(id)
	if !ok {
		wf = s.workflows[0]
	}
	s.render(w, "mapping.html", s.mappingView(wf.ID(), sampleFor(wf.ID())))
}

func (s *Server) handleMappingPreview(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflow(r.FormValue("workflow"))
	if !ok {
		http.Error(w, "unknown workflow", http.StatusBadRequest)
		return
	}
	sourceJSON := r.FormValue("source_json")
	view := s.mappingView(wf.ID(), sourceJSON)

	p, err := wf.PreviewJSON(sourceJSON)
	if err != nil {
		view.Error = err.Error()
		s.render(w, "mapping.html", view)
		return
	}
	view.Result = &mappingResult{CanonicalJSON: p.CanonicalJSON, TargetJSON: p.TargetJSON, IdempotencyKey: p.IdempotencyKey}
	s.render(w, "mapping.html", view)
}

func (s *Server) mappingView(selected, sourceJSON string) mappingView {
	v := mappingView{Selected: selected, SourceJSON: sourceJSON}
	for _, wf := range s.workflows {
		v.Workflows = append(v.Workflows, workflowView{ID: wf.ID(), Schema: wf.Schema()})
	}
	return v
}
