package ports

import (
	"context"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type LLMProvider interface {
	Name() string
	Generate(ctx context.Context, req domain.ProviderRequest) (*domain.ProviderResponse, error)
}

type SchemaValidator interface {
	ValidateSchema(schemaJSON string) error
	ValidatePayload(schemaJSON string, payloadJSON string) error
}

type RateLimiter interface {
	Allow(ctx context.Context, priority domain.Priority) (bool, error)
}

type CircuitBreaker interface {
	Allow(model string) bool
	RecordSuccess(model string)
	RecordFailure(model string)
}

type MetricsRecorder interface {
	RecordRequest(caller, task, model, status string, usage domain.UsageMetadata, usedFallback bool)
	RecordCircuitOpen(model string)
}
