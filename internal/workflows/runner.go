package workflows

import (
	"context"
	"log/slog"
	"time"
)

// Runnable is a single poll -> map -> push cycle.
type Runnable interface {
	Run(ctx context.Context) error
}

// RunOnInterval runs w once immediately, then again every interval, until
// ctx is canceled. Errors are logged, not fatal: a failed cycle doesn't
// stop future polls.
func RunOnInterval(ctx context.Context, interval time.Duration, logger *slog.Logger, name string, w Runnable) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := w.Run(ctx); err != nil {
			logger.ErrorContext(ctx, "workflow run failed", "workflow", name, "error", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// AutoPoller runs each workflow in order, once per cycle, skipping those
// whose auto-poll switch is off. Order matters when workflows depend on one
// another (contacts before deals); a failing workflow is logged and does not
// stop the ones after it. The switch is re-read every cycle, so UI toggles
// take effect without a restart.
type AutoPoller struct {
	Workflows []Workflow
	// Extra, if set, supplies workflows that can change while running
	// (composed flows edited on the canvas); they run after Workflows.
	Extra   func() []Workflow
	Enabled func(ctx context.Context, workflowID string) (bool, error)
	Logger  *slog.Logger
}

func (a AutoPoller) Run(ctx context.Context) error {
	all := a.Workflows
	if a.Extra != nil {
		all = append(append([]Workflow{}, all...), a.Extra()...)
	}
	for _, w := range all {
		on, err := a.Enabled(ctx, w.ID())
		if err != nil {
			a.Logger.ErrorContext(ctx, "read auto-poll setting failed", "workflow", w.ID(), "error", err)
			continue
		}
		if !on {
			continue
		}
		if err := w.Run(ctx); err != nil {
			a.Logger.ErrorContext(ctx, "workflow run failed", "workflow", w.ID(), "error", err)
		}
	}
	return nil
}
