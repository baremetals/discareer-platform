package obsadapter

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type Metrics struct {
	requestsTotal    metric.Int64Counter
	tokensTotal      metric.Int64Counter
	fallbacksTotal   metric.Int64Counter
	circuitOpenTotal metric.Int64Counter
	latencyMs        metric.Float64Histogram
}

func NewMetrics() *Metrics {
	meter := otel.Meter("discareer.ai-gateway")
	reqCounter, _ := meter.Int64Counter("ai_requests_total", metric.WithDescription("Total AI gateway requests"))
	tokCounter, _ := meter.Int64Counter("ai_tokens_total", metric.WithDescription("Total AI tokens consumed"))
	fbCounter, _ := meter.Int64Counter("ai_fallbacks_total", metric.WithDescription("Total AI requests served by fallback model"))
	cbCounter, _ := meter.Int64Counter("ai_circuit_open_total", metric.WithDescription("Total AI requests rejected by open circuit breaker"))
	latHist, _ := meter.Float64Histogram("ai_request_duration_ms", metric.WithDescription("End-to-end AI request latency in ms"))

	return &Metrics{
		requestsTotal:    reqCounter,
		tokensTotal:      tokCounter,
		fallbacksTotal:   fbCounter,
		circuitOpenTotal: cbCounter,
		latencyMs:        latHist,
	}
}

func (m *Metrics) RecordRequest(caller, task, model, status string, usage domain.UsageMetadata, usedFallback bool) {
	if m == nil {
		return
	}
	ctx := context.Background()
	attrs := metric.WithAttributes(
		attribute.String("caller_service", caller),
		attribute.String("task_name", task),
		attribute.String("model", model),
		attribute.String("status", status),
	)
	m.requestsTotal.Add(ctx, 1, attrs)
	if usage.LatencyMs > 0 {
		m.latencyMs.Record(ctx, float64(usage.LatencyMs), attrs)
	}
	if usage.InputTokens > 0 {
		m.tokensTotal.Add(ctx, int64(usage.InputTokens), metric.WithAttributes(
			attribute.String("caller_service", caller),
			attribute.String("task_name", task),
			attribute.String("model", model),
			attribute.String("direction", "input"),
		))
	}
	if usage.OutputTokens > 0 {
		m.tokensTotal.Add(ctx, int64(usage.OutputTokens), metric.WithAttributes(
			attribute.String("caller_service", caller),
			attribute.String("task_name", task),
			attribute.String("model", model),
			attribute.String("direction", "output"),
		))
	}
	if usedFallback {
		m.fallbacksTotal.Add(ctx, 1, attrs)
	}
}

func (m *Metrics) RecordCircuitOpen(model string) {
	if m == nil {
		return
	}
	m.circuitOpenTotal.Add(context.Background(), 1, metric.WithAttributes(attribute.String("model", model)))
}
