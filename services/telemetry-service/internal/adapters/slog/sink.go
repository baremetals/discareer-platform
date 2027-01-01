package slogadapter

import (
	"context"
	"log/slog"

	"discareer.co.uk/telemetry-service/internal/domain"
)

type Sink struct {
	logger *slog.Logger
}

func NewSink(logger *slog.Logger) *Sink {
	if logger == nil {
		logger = slog.Default()
	}
	return &Sink{logger: logger}
}

func (s *Sink) Emit(ctx context.Context, entry domain.ScrubbedLog) {
	attrs := make([]any, 0, 26)
	attrs = append(attrs,
		"event", "client_error",
		"client_platform", entry.Platform,
		"client_env", entry.Environment,
		"error_type", entry.ErrorType,
	)
	if entry.ClientSource != "" {
		attrs = append(attrs, "client_source", entry.ClientSource)
	}
	if entry.AppVersion != "" {
		attrs = append(attrs, "app_version", entry.AppVersion)
	}
	if entry.BuildNumber != "" {
		attrs = append(attrs, "build_number", entry.BuildNumber)
	}
	if entry.OSVersion != "" {
		attrs = append(attrs, "os_version", entry.OSVersion)
	}
	if entry.Endpoint != "" {
		attrs = append(attrs, "endpoint", entry.Endpoint)
	}
	if entry.Screen != "" {
		attrs = append(attrs, "screen", entry.Screen)
	}
	if entry.StatusCode != nil {
		attrs = append(attrs, "status_code", *entry.StatusCode)
	}
	if entry.UserID != nil {
		attrs = append(attrs, "client_user_id", entry.UserID)
	}
	if entry.Stack != "" {
		attrs = append(attrs, "stack", entry.Stack)
	}
	if entry.Context != nil {
		attrs = append(attrs, "context", entry.Context)
	}

	if entry.Level == domain.LevelWarning {
		s.logger.WarnContext(ctx, entry.LogLine, attrs...)
		return
	}
	s.logger.ErrorContext(ctx, entry.LogLine, attrs...)
}
