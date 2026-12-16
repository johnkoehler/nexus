package workflows

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

type stubWorkflow struct {
	Workflow
	id   string
	runs int
}

func (s *stubWorkflow) ID() string                { return s.id }
func (s *stubWorkflow) Run(context.Context) error { s.runs++; return nil }

func TestAutoPoller_SkipsDisabledWorkflows(t *testing.T) {
	on, off := &stubWorkflow{id: "on"}, &stubWorkflow{id: "off"}
	p := AutoPoller{
		Workflows: []Workflow{on, off},
		Enabled:   func(_ context.Context, id string) (bool, error) { return id == "on", nil },
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if on.runs != 1 || off.runs != 0 {
		t.Errorf("runs on=%d off=%d, want 1 and 0", on.runs, off.runs)
	}
}
