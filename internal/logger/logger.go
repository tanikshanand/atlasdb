package logger

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

type CtxKey string

const (
	RequestIDKey CtxKey = "request_id"
	NodeIDKey    CtxKey = "node_id"
)

// InitLogger initializes the global slog structured logger.
func InitLogger(levelStr, format string) {
	var level slog.Level
	switch strings.ToUpper(levelStr) {
	case "DEBUG":
		level = slog.LevelDebug
	case "WARN":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{
		Level: level,
	}

	var handler slog.Handler
	if strings.ToLower(format) == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	// Wrap in a custom handler to inject Context RequestID and NodeID automatically
	logger := slog.New(&contextualHandler{Handler: handler})
	slog.SetDefault(logger)
}

type contextualHandler struct {
	slog.Handler
}

func (h *contextualHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		return h.Handler.Handle(ctx, r)
	}
	if reqID, ok := ctx.Value(RequestIDKey).(string); ok && reqID != "" {
		r.AddAttrs(slog.String("request_id", reqID))
	}
	if nodeID, ok := ctx.Value(NodeIDKey).(string); ok && nodeID != "" {
		r.AddAttrs(slog.String("node_id", nodeID))
	}
	return h.Handler.Handle(ctx, r)
}
