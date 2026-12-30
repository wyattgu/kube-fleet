// Package progress emits structured lifecycle events without command arguments or credentials.
package progress

import (
	"log/slog"
	"time"
)

func Start(operation string, attrs ...any) func(error) {
	start := time.Now()
	fields := append([]any{"operation", operation}, attrs...)
	slog.Info("operation started", fields...)
	return func(err error) {
		result := append(append([]any{}, fields...), "duration", time.Since(start).Round(time.Millisecond).String())
		if err != nil {
			slog.Error("operation failed", append(result, "error", err.Error())...)
		} else {
			slog.Info("operation completed", result...)
		}
	}
}
