package application

import (
	"context"
	"strings"

	"discareer.co.uk/telemetry-service/internal/domain"
	"discareer.co.uk/telemetry-service/internal/ports"
)

type TelemetryService struct {
	sink        ports.LogSink
	metrics     ports.MetricsRecorder
	environment string
}

func NewTelemetryService(sink ports.LogSink, metrics ports.MetricsRecorder, environment string) *TelemetryService {
	env := strings.TrimSpace(environment)
	if env == "" {
		env = "development"
	}
	return &TelemetryService{
		sink:        sink,
		metrics:     metrics,
		environment: env,
	}
}

func (s *TelemetryService) IngestClientLog(ctx context.Context, input domain.ClientLogInput) error {
	if err := input.NormalizeAndValidate(); err != nil {
		return err
	}

	scrubbed := input.Scrub(s.environment)
	if s.sink != nil {
		s.sink.Emit(ctx, scrubbed)
	}
	if s.metrics != nil {
		s.metrics.RecordClientLog(ctx, scrubbed.Level, scrubbed.Platform)
	}
	return nil
}
