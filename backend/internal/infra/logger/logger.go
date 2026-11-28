package logger

import (
	"context"
	"io"
	"log/slog"
	"os"

	"simple_bilibili/backend/internal/infra/rocketmq"
)

func New(mode string) *slog.Logger {
	level := slog.LevelInfo
	if mode == "debug" {
		level = slog.LevelDebug
	}
	return slog.New(NewHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

func NewHandler(out io.Writer, options *slog.HandlerOptions) slog.Handler {
	return traceHandler{slog.NewJSONHandler(out, options)}
}

type traceHandler struct{ slog.Handler }

func (h traceHandler) Handle(ctx context.Context, record slog.Record) error {
	if traceID := rocketmq.TraceIDFromContext(ctx); traceID != "" {
		record.AddAttrs(slog.String("trace_id", traceID))
	}
	return h.Handler.Handle(ctx, record)
}

func (h traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return traceHandler{h.Handler.WithAttrs(attrs)}
}

func (h traceHandler) WithGroup(name string) slog.Handler {
	return traceHandler{h.Handler.WithGroup(name)}
}
