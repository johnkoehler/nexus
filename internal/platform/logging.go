package platform

import (
	"log/slog"
	"os"
)

// NewLogger builds the structured logger used across the app. Callers pass
// the *slog.Logger down explicitly instead of relying on slog's default.
func NewLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
