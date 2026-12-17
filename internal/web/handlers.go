package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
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
		PollError: r.URL.Query().Get("poll_error"),
	}
	s.checkMu.Lock()
	for _, c := range s.checks {
		cv := checkView{Name: c.Name, Role: c.Role, Target: c.Target}
		if res, ok := s.lastCheck[c.Name]; ok {
			cv.Checked, cv.OK, cv.Error, cv.At, cv.Latency = true, res.Err == "", res.Err, res.At, res.Latency.Round(time.Millisecond)
		}
		view.Checks = append(view.Checks, cv)
	}
	s.checkMu.Unlock()

	for _, wf := range s.allWorkflows() {
		cursor, err := s.cursors.Get(ctx, wf.CursorKey())
		if err != nil {
			s.logger.Error("load cursor failed", "workflow", wf.ID(), "error", err)
		}
		on, err := s.autoPoll.Enabled(ctx, wf.ID())
		if err != nil {
			s.logger.Error("load auto-poll failed", "workflow", wf.ID(), "error", err)
		}
		view.Workflows = append(view.Workflows, workflowView{ID: wf.ID(), Schema: wf.Schema(), Cursor: cursor, AutoPoll: on})
	}

	for _, rec := range all {
		switch rec.Status {
		case runs.StatusSynced:
			view.SyncedCount++
		case runs.StatusSkippedIdempotent, runs.StatusSkippedOrigin:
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

// handleSetAutoPoll switches a workflow's background polling on or off.
// The optional "next" form field is a local path to return to.
func (s *Server) handleSetAutoPoll(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflow(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	enabled := r.FormValue("enabled") == "true"
	if err := s.autoPoll.Set(r.Context(), wf.ID(), enabled); err != nil {
		s.logger.Error("set auto-poll failed", "workflow", wf.ID(), "error", err)
	}
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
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
		wf = s.allWorkflows()[0]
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
	for _, wf := range s.allWorkflows() {
		v.Workflows = append(v.Workflows, workflowView{ID: wf.ID(), Schema: wf.Schema()})
	}
	return v
}

func (s *Server) handleWorkflowsList(w http.ResponseWriter, r *http.Request) {
	var view workflowsListView
	for _, wf := range s.allWorkflows() {
		def := wf.Describe()
		view.Workflows = append(view.Workflows, workflowListItem{
			ID:          wf.ID(),
			Schema:      wf.Schema(),
			Description: def.Description,
			Source:      def.Source.System,
			Target:      def.Target.System,
			DependsOn:   def.DependsOn,
		})
	}
	s.render(w, "workflows.html", view)
}

func (s *Server) handleWorkflowDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, ok := s.workflow(r.PathValue("id"))
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		s.render(w, "workflow_detail.html", workflowDetailView{NotFound: true})
		return
	}

	view := workflowDetailView{
		ID:        wf.ID(),
		Schema:    wf.Schema(),
		CursorKey: wf.CursorKey(),
		Def:       wf.Describe(),
		Canvas:    s.canvasFor(wf),
	}
	cursor, err := s.cursors.Get(ctx, wf.CursorKey())
	if err != nil {
		s.logger.Error("load cursor failed", "workflow", wf.ID(), "error", err)
	}
	view.Cursor = cursor
	if view.AutoPoll, err = s.autoPoll.Enabled(ctx, wf.ID()); err != nil {
		s.logger.Error("load auto-poll failed", "workflow", wf.ID(), "error", err)
	}

	all, err := s.runsStore.List(ctx)
	if err != nil {
		s.logger.Error("list runs failed", "error", err)
	}
	for _, rec := range all {
		if rec.WorkflowID == wf.ID() {
			view.Runs = append(view.Runs, rec)
			if len(view.Runs) == 10 {
				break
			}
		}
	}
	s.render(w, "workflow_detail.html", view)
}

// handlePing pings every configured system with an authenticated request and
// remembers the results for the dashboard.
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	results := make([]CheckResult, len(s.checks))
	var wg sync.WaitGroup
	for i, c := range s.checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			start := time.Now()
			res := CheckResult{At: start.UTC()}
			if err := c.Ping(ctx); err != nil {
				res.Err = err.Error()
				s.logger.Warn("ping failed", "system", c.Name, "error", err)
			}
			res.Latency = time.Since(start)
			results[i] = res
		}()
	}
	wg.Wait()

	s.checkMu.Lock()
	for i, c := range s.checks {
		s.lastCheck[c.Name] = results[i]
	}
	s.checkMu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
