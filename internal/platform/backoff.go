package platform

import (
	"context"
	"time"
)

// RetryPolicy configures Retry. The zero value means "try once".
type RetryPolicy struct {
	MaxAttempts int           // total attempts, including the first
	BaseDelay   time.Duration // delay before the 2nd attempt; doubles each time
	MaxDelay    time.Duration // cap on a single delay; 0 = uncapped
}

// Retry calls fn until it succeeds, returns an error retryable reports as
// non-retryable, attempts run out, or ctx is canceled. Connectors only
// classify errors; the retry policy itself belongs to workflows.
func Retry(ctx context.Context, p RetryPolicy, retryable func(error) bool, fn func(context.Context) error) error {
	attempts := max(p.MaxAttempts, 1)
	delay := p.BaseDelay

	var err error
	for i := 1; ; i++ {
		if err = fn(ctx); err == nil {
			return nil
		}
		if i >= attempts || !retryable(err) {
			return err
		}

		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		delay *= 2
		if p.MaxDelay > 0 && delay > p.MaxDelay {
			delay = p.MaxDelay
		}
	}
}
