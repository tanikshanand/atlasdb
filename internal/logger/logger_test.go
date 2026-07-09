package logger

import (
	"context"
	"log/slog"
	"testing"
)

func TestLoggerInitialization(t *testing.T) {
	// Initialize logger
	InitLogger("DEBUG", "json")

	// Verify contextual logging wraps without panicking
	ctx := context.WithValue(context.Background(), RequestIDKey, "test-req-123")
	ctx = context.WithValue(ctx, NodeIDKey, "node-1")

	slog.InfoContext(ctx, "checking logger context tracking")
}
