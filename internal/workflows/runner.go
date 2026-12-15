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

// Sequence runs each workflow in order, once per cycle. Order matters when
// workflows depend on one another (contacts before deals); a failing
// workflow is logged and does not stop the ones after it.
type Sequence struct {
	Workflows []Workflow
	Logger    *slog.Logger
}

func (s Sequence) Run(ctx context.Context) error {
	for _, w := range s.Workflows {
		if err := w.Run(ctx); err != nil {
			s.Logger.ErrorContext(ctx, "workflow run failed", "workflow", w.ID(), "error", err)
		}
	}
	return nil
}
