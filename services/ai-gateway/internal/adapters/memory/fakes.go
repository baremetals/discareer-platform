package memory

import (
	"context"
	"encoding/json"
	"sync"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type ProviderCall struct {
	Model              string
	SystemInstruction  string
	UserPrompt         string
	ResponseJSONSchema string
	Temperature        *float32
}

type FakeLLMProvider struct {
	mu      sync.Mutex
	Calls   []ProviderCall
	Handler func(callIndex int, req domain.ProviderRequest) (*domain.ProviderResponse, error)
}

func (f *FakeLLMProvider) Name() string { return "fake-gemini" }

func (f *FakeLLMProvider) Generate(_ context.Context, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
	f.mu.Lock()
	idx := len(f.Calls)
	f.Calls = append(f.Calls, ProviderCall{
		Model:              req.Model,
		SystemInstruction:  req.SystemInstruction,
		UserPrompt:         req.UserPrompt,
		ResponseJSONSchema: req.ResponseJSONSchema,
		Temperature:        req.Temperature,
	})
	handler := f.Handler
	f.mu.Unlock()

	if handler == nil {
		return &domain.ProviderResponse{
			Text:         "ok",
			FinishReason: "STOP",
			Usage:        domain.UsageMetadata{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
		}, nil
	}
	return handler(idx, req)
}

type FakeSchemaValidator struct {
	mu                 sync.Mutex
	ValidateSchemaErr  error
	ValidatePayloadFn  func(schemaJSON, payloadJSON string) error
	PayloadValidations int
}

func (f *FakeSchemaValidator) ValidateSchema(schemaJSON string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ValidateSchemaErr != nil {
		return f.ValidateSchemaErr
	}
	var js map[string]any
	if err := json.Unmarshal([]byte(schemaJSON), &js); err != nil {
		return domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "invalid json schema")
	}
	return nil
}

func (f *FakeSchemaValidator) ValidatePayload(schemaJSON, payloadJSON string) error {
	f.mu.Lock()
	f.PayloadValidations++
	fn := f.ValidatePayloadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(schemaJSON, payloadJSON)
	}
	var js any
	if err := json.Unmarshal([]byte(payloadJSON), &js); err != nil {
		return domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", err.Error())
	}
	return nil
}

type FakeRateLimiter struct {
	mu      sync.Mutex
	AllowFn func(priority domain.Priority) (bool, error)
	Calls   int
}

func (f *FakeRateLimiter) Allow(_ context.Context, priority domain.Priority) (bool, error) {
	f.mu.Lock()
	f.Calls++
	fn := f.AllowFn
	f.mu.Unlock()
	if fn != nil {
		return fn(priority)
	}
	return true, nil
}

type FakeCircuitBreaker struct {
	mu        sync.Mutex
	OpenModel map[string]bool
	Successes map[string]int
	Failures  map[string]int
}

func NewFakeCircuitBreaker() *FakeCircuitBreaker {
	return &FakeCircuitBreaker{
		OpenModel: make(map[string]bool),
		Successes: make(map[string]int),
		Failures:  make(map[string]int),
	}
}

func (f *FakeCircuitBreaker) Allow(model string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.OpenModel[model]
}

func (f *FakeCircuitBreaker) RecordSuccess(model string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Successes[model]++
}

func (f *FakeCircuitBreaker) RecordFailure(model string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Failures[model]++
}

type RecordedMetric struct {
	Caller       string
	Task         string
	Model        string
	Status       string
	Usage        domain.UsageMetadata
	UsedFallback bool
}

type FakeMetricsRecorder struct {
	mu          sync.Mutex
	Records     []RecordedMetric
	CircuitOpen []string
}

func (f *FakeMetricsRecorder) RecordRequest(caller, task, model, status string, usage domain.UsageMetadata, usedFallback bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Records = append(f.Records, RecordedMetric{
		Caller:       caller,
		Task:         task,
		Model:        model,
		Status:       status,
		Usage:        usage,
		UsedFallback: usedFallback,
	})
}

func (f *FakeMetricsRecorder) RecordCircuitOpen(model string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CircuitOpen = append(f.CircuitOpen, model)
}
