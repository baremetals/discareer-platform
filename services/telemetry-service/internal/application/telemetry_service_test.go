package application_test

import (
	"context"
	"errors"
	"testing"

	"discareer.co.uk/telemetry-service/internal/adapters/memory"
	"discareer.co.uk/telemetry-service/internal/application"
	"discareer.co.uk/telemetry-service/internal/domain"
)

func TestTelemetryService_IngestEmitsScrubbedLogAndBoundedMetrics(t *testing.T) {
	sink := memory.NewSink()
	metrics := memory.NewMetrics()
	svc := application.NewTelemetryService(sink, metrics, "production")

	err := svc.IngestClientLog(context.Background(), domain.ClientLogInput{
		Level:    "warning",
		Platform: "android",
		Message:  "Timeout for bob@discareer.co.uk",
		Endpoint: "/api/users/me?code=999999",
	})
	if err != nil {
		t.Fatalf("IngestClientLog: %v", err)
	}
	if len(sink.Entries) != 1 {
		t.Fatalf("expected 1 emitted log, got %d", len(sink.Entries))
	}
	if sink.Entries[0].Endpoint != "/api/users/me" {
		t.Fatalf("expected stripped endpoint, got %q", sink.Entries[0].Endpoint)
	}
	if len(metrics.Events) != 1 || metrics.Events[0].Level != "warning" || metrics.Events[0].Platform != "android" {
		t.Fatalf("unexpected metric events: %+v", metrics.Events)
	}

	if err := svc.IngestClientLog(context.Background(), domain.ClientLogInput{}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation on empty message, got %v", err)
	}
}
