package ports

import (
	"context"
	"time"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type LLMProvider interface {
	Name() string
	Generate(ctx context.Context, req domain.ProviderRequest) (*domain.ProviderResponse, error)
}

type StreamingLLMProvider interface {
	GenerateStream(ctx context.Context, req domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error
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

// JobStateStore implements 2-phase Redis idempotency (processing -> done / DEL on transient error).
type JobStateStore interface {
	AcquireProcessing(ctx context.Context, jobID string, ttl time.Duration) (acquired bool, existingState string, err error)
	MarkDone(ctx context.Context, jobID string, ttl time.Duration) error
	Release(ctx context.Context, jobID string) error
}

type AsyncResultPublisher interface {
	PublishCompleted(ctx context.Context, res domain.AsyncJobCompleted) error
	PublishFailed(ctx context.Context, failure domain.AsyncJobFailed) error
	PublishDelayedRetry(ctx context.Context, job domain.AsyncJobRequest) error
}
