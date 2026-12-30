package application

import (
	"context"
	"testing"

	"discareer.co.uk/ai-gateway/internal/adapters/memory"
	"discareer.co.uk/ai-gateway/internal/domain"
)

func sampleAsyncJob() domain.AsyncJobRequest {
	return domain.AsyncJobRequest{
		JobID:         "job-score2-001",
		CallerService: "assessment-service",
		TaskName:      "score2_eval",
		CorrelationID: "sess-99",
		UserID:        "uid-1",
		Tier:          domain.ModelTierReasoning,
		Mode:          "structured",
		UserPrompt:    "Evaluate roles",
		JSONSchema:    `{"type":"object"}`,
		Attempt:       1,
	}
}

func TestAsyncJob_TwoPhaseIdempotency_RetryAllowedAndDoneSkipped(t *testing.T) {
	calls := 0
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
			calls++
			if calls <= 2 {
				return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "503")
			}
			return &domain.ProviderResponse{Text: `{"score":85}`, FinishReason: "STOP"}, nil
		},
	}
	inf := NewInferenceService(provider, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:     testRouterConfig(),
		MaxRetries: 1,
		SleepFunc:  noSleep,
	})
	state := memory.NewFakeJobStateStore()
	pub := &memory.FakeAsyncResultPublisher{}
	proc := NewAsyncJobProcessor(inf, state, pub)

	// Attempt 1 hits transient 503 -> MUST release processing key and publish delayed retry with Attempt=2.
	disp1, err := proc.ProcessJob(context.Background(), sampleAsyncJob())
	if err != nil || disp1 != domain.DispositionAck {
		t.Fatalf("expected ack + delayed retry on transient error, got disp=%v err=%v", disp1, err)
	}
	if len(pub.Retries) != 1 || pub.Retries[0].Attempt != 2 {
		t.Fatalf("expected 1 retry with Attempt=2, got %+v", pub.Retries)
	}
	if _, exists := state.States["job-score2-001"]; exists {
		t.Fatal("expected processing key released after transient failure")
	}

	// Attempt 2 succeeds -> publishes ai.job.completed and marks state=done.
	disp2, err := proc.ProcessJob(context.Background(), pub.Retries[0])
	if err != nil || disp2 != domain.DispositionAck {
		t.Fatalf("expected ack on Attempt 2 success, got disp=%v err=%v", disp2, err)
	}
	if len(pub.Completed) != 1 || pub.Completed[0].Output != `{"score":85}` || state.States["job-score2-001"] != "done" {
		t.Fatalf("unexpected completed state: completed=%+v state=%v", pub.Completed, state.States)
	}

	// Redelivery of completed job_id -> skipped without calling Gemini again!
	disp3, err := proc.ProcessJob(context.Background(), sampleAsyncJob())
	if err != nil || disp3 != domain.DispositionAck {
		t.Fatalf("expected idempotent skip ack, got disp=%v err=%v", disp3, err)
	}
	if calls != 3 {
		t.Fatalf("expected duplicate redelivery skipped (3 total calls), got %d", calls)
	}
}

func TestAsyncJob_ConcurrentProcessingDelayedWithoutIncrementingAttempt(t *testing.T) {
	inf := NewInferenceService(&memory.FakeLLMProvider{}, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})
	state := memory.NewFakeJobStateStore()
	state.States["job-score2-001"] = "processing"
	pub := &memory.FakeAsyncResultPublisher{}
	proc := NewAsyncJobProcessor(inf, state, pub)

	disp, err := proc.ProcessJob(context.Background(), sampleAsyncJob())
	if err != nil || disp != domain.DispositionAck {
		t.Fatalf("expected ack + delay on concurrent redelivery, got disp=%v err=%v", disp, err)
	}
	if len(pub.Retries) != 1 || pub.Retries[0].Attempt != 1 {
		t.Fatalf("expected Attempt NOT incremented on concurrent processing delay, got %+v", pub.Retries)
	}
}

func TestAsyncJob_PermanentErrorRoutesToFailedAndDLQ(t *testing.T) {
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
			return nil, domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", "unsafe")
		},
	}
	inf := NewInferenceService(provider, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, InferenceConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})
	state := memory.NewFakeJobStateStore()
	pub := &memory.FakeAsyncResultPublisher{}
	proc := NewAsyncJobProcessor(inf, state, pub)

	disp, err := proc.ProcessJob(context.Background(), sampleAsyncJob())
	if err == nil || disp != domain.DispositionDeadLetter {
		t.Fatalf("expected DispositionDeadLetter on safety block, got disp=%v err=%v", disp, err)
	}
	if len(pub.Failed) != 1 || pub.Failed[0].ErrorCode != "SAFETY_BLOCKED" || pub.Failed[0].Retryable {
		t.Fatalf("unexpected failed event: %+v", pub.Failed)
	}
	if len(pub.Retries) != 0 || state.States["job-score2-001"] != "done" {
		t.Fatalf("expected zero retries and state=done, retries=%+v state=%v", pub.Retries, state.States)
	}
}
