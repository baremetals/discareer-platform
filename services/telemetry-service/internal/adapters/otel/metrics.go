package oteladapter

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type Metrics struct {
	ingested metric.Int64Counter
}

func NewMetrics() *Metrics {
	meter := otel.Meter("discareer.telemetry-service")
	counter, _ := meter.Int64Counter(
		"discareer.client_logs.ingested",
		metric.WithDescription("Total client error logs ingested by level and platform"),
	)
	return &Metrics{ingested: counter}
}

// RecordClientLog records strictly bounded low-cardinality attributes (level, platform only).
func (m *Metrics) RecordClientLog(ctx context.Context, level, platform string) {
	if m == nil || m.ingested == nil {
		return
	}
	m.ingested.Add(ctx, 1, metric.WithAttributes(
		attribute.String("level", level),
		attribute.String("platform", platform),
	))
}
