package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/ai-gateway/internal/adapters/memory"
	"discareer.co.uk/ai-gateway/internal/domain"
)

func testRouterConfig() domain.ModelRouterConfig {
	zero := int32(0)
	return domain.ModelRouterConfig{
		domain.ModelTierFast:      {PrimaryModel: "gemini-2.5-flash-lite", FallbackModel: "gemini-2.5-flash", ThinkingBudget: &zero},
		domain.ModelTierBalanced:  {PrimaryModel: "gemini-2.5-flash", FallbackModel: "gemini-2.5-flash-lite"},
		domain.ModelTierReasoning: {PrimaryModel: "gemini-2.5-flash", FallbackModel: "gemini-2.5-flash-lite"},
	}
}

func noSleep(_ context.Context, _ time.Duration) error { return nil }

func validMeta() domain.CallerMetadata {
	return domain.CallerMetadata{
		CallerService: "profile-service",
		TaskName:      "parse_cv",
		UserID:        "uid-123",
		Priority:      domain.PriorityInteractive,
	}
}

func TestGenerateText_HappyPath(t *testing.T) {
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
			if req.Model != "gemini-2.5-flash" {
				t.Errorf("expected primary balanced model, got %s", req.Model)
			}
			return &domain.ProviderResponse{
				Text:         "Polished CV summary",
				FinishReason: "STOP",
				Usage:        domain.UsageMetadata{InputTokens: 42, OutputTokens: 18, TotalTokens: 60},
			}, nil
		},
	}
	metrics := &memory.FakeMetricsRecorder{}
	svc := NewInferenceService(provider, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), metrics, InferenceConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})

	res, err := svc.GenerateText(context.Background(), domain.GenerateTextRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierBalanced,
		UserPrompt: "Rewrite my summary",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Text != "Polished CV summary" || res.ModelUsed != "gemini-2.5-flash" || res.UsedFallback {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(metrics.Records) != 1 || metrics.Records[0].Status != "ok" || metrics.Records[0].Usage.TotalTokens != 60 {
		t.Fatalf("unexpected metrics: %+v", metrics.Records)
	}
}

func TestGenerateText_NeverReturnsErrorStringAsValidText(t *testing.T) {
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
			return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "upstream 503")
		},
	}
	svc := NewInferenceService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:     testRouterConfig(),
		MaxRetries: 2,
		SleepFunc:  noSleep,
	})

	res, err := svc.GenerateText(context.Background(), domain.GenerateTextRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierBalanced,
		UserPrompt: "Rewrite my CV",
	})
	if !errors.Is(err, domain.ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if res != nil {
		t.Fatalf("expected nil result on error, got %+v", res)
	}
}

func TestGenerateText_429RetriesWithBackoffAndSucceeds(t *testing.T) {
	attempts := 0
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
			attempts++
			if attempts < 3 {
				return nil, domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", "429")
			}
			return &domain.ProviderResponse{Text: "recovered", FinishReason: "STOP"}, nil
		},
	}
	svc := NewInferenceService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:     testRouterConfig(),
		MaxRetries: 3,
		SleepFunc:  noSleep,
	})

	res, err := svc.GenerateText(context.Background(), domain.GenerateTextRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierBalanced,
		UserPrompt: "Draft answer",
	})
	if err != nil {
		t.Fatalf("expected recovery after retries, got %v", err)
	}
	if res.Text != "recovered" || attempts != 3 {
		t.Fatalf("unexpected recovery state: res=%+v attempts=%d", res, attempts)
	}
}

func TestGenerateText_404FallbackDoesNotMutateGlobalModel(t *testing.T) {
	callCount := 0
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
			callCount++
			// First request hits 404 on primary, succeeds on fallback.
			if callCount == 1 && req.Model == "gemini-2.5-flash" {
				return nil, domain.NewError(domain.ErrModelNotFound, "MODEL_NOT_FOUND", "404")
			}
			return &domain.ProviderResponse{Text: "ok from " + req.Model, FinishReason: "STOP"}, nil
		},
	}
	svc := NewInferenceService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})

	res1, err := svc.GenerateText(context.Background(), domain.GenerateTextRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierBalanced,
		UserPrompt: "req 1",
	})
	if err != nil {
		t.Fatalf("req 1 failed: %v", err)
	}
	if !res1.UsedFallback || res1.ModelUsed != "gemini-2.5-flash-lite" {
		t.Fatalf("expected fallback on req 1, got %+v", res1)
	}

	// Second request MUST start with primary model again (no global singleton mutation!).
	res2, err := svc.GenerateText(context.Background(), domain.GenerateTextRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierBalanced,
		UserPrompt: "req 2",
	})
	if err != nil {
		t.Fatalf("req 2 failed: %v", err)
	}
	if res2.UsedFallback || res2.ModelUsed != "gemini-2.5-flash" {
		t.Fatalf("expected primary model on req 2 without mutation, got %+v", res2)
	}
}

func TestGenerateStructured_ValidatesAndAutoRepairsOnce(t *testing.T) {
	schema := `{"type":"object","required":["full_name"],"properties":{"full_name":{"type":"string"}}}`
	validator := &memory.FakeSchemaValidator{
		ValidatePayloadFn: func(_, payload string) error {
			var m map[string]any
			if err := json.Unmarshal([]byte(payload), &m); err != nil {
				return domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", "invalid json")
			}
			if _, ok := m["full_name"]; !ok {
				return domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", "missing full_name")
			}
			return nil
		},
	}

	t.Run("repairs on first mismatch and succeeds", func(t *testing.T) {
		provider := &memory.FakeLLMProvider{
			Handler: func(idx int, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
				if idx == 0 {
					return &domain.ProviderResponse{Text: `{"wrong":"field"}`, FinishReason: "STOP", Usage: domain.UsageMetadata{TotalTokens: 10}}, nil
				}
				if req.Temperature == nil || *req.Temperature != 0.0 {
					t.Errorf("expected deterministic 0.0 temperature on repair")
				}
				return &domain.ProviderResponse{Text: `{"full_name":"Ada Lovelace"}`, FinishReason: "STOP", Usage: domain.UsageMetadata{TotalTokens: 12}}, nil
			},
		}
		svc := NewInferenceService(provider, validator, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
			Models:    testRouterConfig(),
			SleepFunc: noSleep,
		})

		res, err := svc.GenerateStructured(context.Background(), domain.GenerateStructuredRequest{
			Meta:       validMeta(),
			Tier:       domain.ModelTierBalanced,
			UserPrompt: "Parse CV",
			JSONSchema: schema,
		})
		if err != nil {
			t.Fatalf("expected repaired success, got %v", err)
		}
		if !res.Repaired || res.JSONPayload != `{"full_name":"Ada Lovelace"}` || res.Usage.TotalTokens != 22 {
			t.Fatalf("unexpected repaired result: %+v", res)
		}
	})

	t.Run("returns ErrSchemaViolation when repair also fails", func(t *testing.T) {
		provider := &memory.FakeLLMProvider{
			Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
				return &domain.ProviderResponse{Text: `{"still":"wrong"}`, FinishReason: "STOP"}, nil
			},
		}
		svc := NewInferenceService(provider, validator, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
			Models:    testRouterConfig(),
			SleepFunc: noSleep,
		})

		_, err := svc.GenerateStructured(context.Background(), domain.GenerateStructuredRequest{
			Meta:       validMeta(),
			Tier:       domain.ModelTierBalanced,
			UserPrompt: "Parse CV",
			JSONSchema: schema,
		})
		if !errors.Is(err, domain.ErrSchemaViolation) {
			t.Fatalf("expected ErrSchemaViolation, got %v", err)
		}
	})
}

func TestGenerateStructured_IgnoresThinkingParts(t *testing.T) {
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
			return &domain.ProviderResponse{
				Parts: []domain.ModelPart{
					{Text: "Let me think step by step about this candidate...", IsThought: true, ThoughtSignature: []byte("sig")},
					{Text: `{"score":88}`, IsThought: false},
				},
				FinishReason: "STOP",
			}, nil
		},
	}
	svc := NewInferenceService(provider, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})

	res, err := svc.GenerateStructured(context.Background(), domain.GenerateStructuredRequest{
		Meta:       validMeta(),
		Tier:       domain.ModelTierReasoning,
		UserPrompt: "Evaluate score 2",
		JSONSchema: `{"type":"object"}`,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.JSONPayload != `{"score":88}` {
		t.Fatalf("expected only non-thought JSON payload, got %q", res.JSONPayload)
	}
}
