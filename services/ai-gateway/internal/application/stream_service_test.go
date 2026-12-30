package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/ai-gateway/internal/adapters/memory"
	"discareer.co.uk/ai-gateway/internal/domain"
)

func TestStreamChat_ParallelToolCallBatchPreservesThoughtSignature(t *testing.T) {
	sig := []byte("opaque-gemini-thought-sig-123")
	provider := &memory.FakeStreamingLLMProvider{
		Handler: func(idx int, req domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
			if idx == 0 {
				// Model emits thinking part with ThoughtSignature + TWO parallel function calls.
				if err := onChunk(domain.StreamChunk{
					ModelPart: &domain.ModelPart{Text: "reasoning", IsThought: true, ThoughtSignature: sig},
				}); err != nil {
					return err
				}
				if err := onChunk(domain.StreamChunk{
					ModelPart: &domain.ModelPart{FunctionCall: &domain.ToolCall{ID: "c1", Name: "check_uk_sponsor", ArgumentsJSON: `{"company_name":"Monzo"}`}},
				}); err != nil {
					return err
				}
				return onChunk(domain.StreamChunk{
					ModelPart:    &domain.ModelPart{FunctionCall: &domain.ToolCall{ID: "c2", Name: "calculate_salary_take_home", ArgumentsJSON: `{"annual_salary":50000}`}},
					FinishReason: "STOP",
					Usage:        &domain.UsageMetadata{InputTokens: 50, OutputTokens: 20, TotalTokens: 70},
				})
			}

			// Verify turn 2 receives preserved ThoughtSignature + BOTH tool results in exact order!
			if len(req.Contents) < 3 {
				t.Fatalf("expected >= 3 conversation turns on second call, got %d", len(req.Contents))
			}
			modelTurn := req.Contents[len(req.Contents)-2]
			if len(modelTurn.Parts) != 3 || string(modelTurn.Parts[0].ThoughtSignature) != string(sig) {
				t.Fatalf("expected ThoughtSignature preserved on model turn, got %+v", modelTurn.Parts)
			}
			toolTurn := req.Contents[len(req.Contents)-1]
			if len(toolTurn.ToolResults) != 2 || toolTurn.ToolResults[0].CallID != "c1" || toolTurn.ToolResults[1].CallID != "c2" {
				t.Fatalf("expected both parallel tool results in order, got %+v", toolTurn.ToolResults)
			}

			if err := onChunk(domain.StreamChunk{TextDelta: "Monzo is licensed "}); err != nil {
				return err
			}
			return onChunk(domain.StreamChunk{
				TextDelta:    "and £50k nets ~£3,250/mo.",
				FinishReason: "STOP",
				Usage:        &domain.UsageMetadata{InputTokens: 90, OutputTokens: 30, TotalTokens: 120},
			})
		},
	}

	svc := NewStreamService(provider, &memory.FakeSchemaValidator{}, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, StreamConfig{
		Models:    testRouterConfig(),
		SleepFunc: noSleep,
	})

	var eventsOut []domain.StreamEvent
	err := svc.RunStream(
		context.Background(),
		domain.ChatStartRequest{
			Meta:        validMeta(),
			Tier:        domain.ModelTierBalanced,
			UserMessage: "Does Monzo sponsor and what is £50k take-home?",
			Tools: []domain.ToolDeclaration{
				{Name: "check_uk_sponsor", Description: "Check sponsor"},
				{Name: "calculate_salary_take_home", Description: "Calc pay"},
			},
		},
		func(ev domain.StreamEvent) error {
			eventsOut = append(eventsOut, ev)
			return nil
		},
		func(_ context.Context, calls []domain.ToolCall) ([]domain.ToolCallResult, error) {
			if len(calls) != 2 {
				t.Fatalf("expected batched 2 parallel calls, got %d", len(calls))
			}
			// Return intentionally out of order to prove matchToolBatchResults restores order!
			return []domain.ToolCallResult{
				{CallID: "c2", ToolName: "calculate_salary_take_home", ResultJSON: `{"monthly_net":3250}`},
				{CallID: "c1", ToolName: "check_uk_sponsor", ResultJSON: `{"is_licensed":true}`},
			}, nil
		},
	)
	if err != nil {
		t.Fatalf("RunStream failed: %v", err)
	}

	last := eventsOut[len(eventsOut)-1]
	if last.Kind != domain.StreamEventDone || last.Done == nil {
		t.Fatalf("expected final done event, got %+v", last)
	}
	if last.Done.FullText != "Monzo is licensed and £50k nets ~£3,250/mo." {
		t.Fatalf("unexpected full text: %q", last.Done.FullText)
	}
	if len(last.Done.ExecutedTools) != 2 || last.Done.Usage.TotalTokens != 190 {
		t.Fatalf("unexpected done metadata: %+v", last.Done)
	}
}

func TestStreamChat_NoRetryAfterFirstTextDelta(t *testing.T) {
	calls := 0
	provider := &memory.FakeStreamingLLMProvider{
		Handler: func(_ int, _ domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
			calls++
			if err := onChunk(domain.StreamChunk{TextDelta: "partial output "}); err != nil {
				return err
			}
			return domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "mid-stream reset")
		},
	}

	svc := NewStreamService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, StreamConfig{
		Models:     testRouterConfig(),
		MaxRetries: 3,
		SleepFunc:  noSleep,
	})

	err := svc.RunStream(
		context.Background(),
		domain.ChatStartRequest{Meta: validMeta(), Tier: domain.ModelTierBalanced, UserMessage: "hi"},
		func(_ domain.StreamEvent) error { return nil },
		nil,
	)
	if !errors.Is(err, domain.ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("MUST NOT retry or fall back after emitting a TextDelta; got %d provider calls", calls)
	}
}

func TestStreamChat_MaxToolIterationsAndToolWaitTimeout(t *testing.T) {
	t.Run("stops at max tool iterations", func(t *testing.T) {
		provider := &memory.FakeStreamingLLMProvider{
			Handler: func(idx int, _ domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
				return onChunk(domain.StreamChunk{
					ModelPart: &domain.ModelPart{FunctionCall: &domain.ToolCall{ID: "loop", Name: "fetch_cv", ArgumentsJSON: `{}`}},
				})
			},
		}
		svc := NewStreamService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, StreamConfig{
			Models:    testRouterConfig(),
			SleepFunc: noSleep,
		})
		var doneEv *domain.StreamDoneResult
		err := svc.RunStream(
			context.Background(),
			domain.ChatStartRequest{Meta: validMeta(), Tier: domain.ModelTierBalanced, UserMessage: "loop", MaxToolIterations: 2},
			func(ev domain.StreamEvent) error {
				if ev.Kind == domain.StreamEventDone {
					doneEv = ev.Done
				}
				return nil
			},
			func(_ context.Context, calls []domain.ToolCall) ([]domain.ToolCallResult, error) {
				return []domain.ToolCallResult{{CallID: calls[0].ID, ToolName: calls[0].Name, ResultJSON: `{}`}}, nil
			},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if doneEv == nil || doneEv.FinishReason != "MAX_TOOL_ITERATIONS" || len(doneEv.ExecutedTools) != 2 {
			t.Fatalf("expected MAX_TOOL_ITERATIONS after 2 calls, got %+v", doneEv)
		}
	})

	t.Run("times out unresponsive tool waiter cleanly", func(t *testing.T) {
		provider := &memory.FakeStreamingLLMProvider{
			Handler: func(_ int, _ domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
				return onChunk(domain.StreamChunk{
					ModelPart: &domain.ModelPart{FunctionCall: &domain.ToolCall{ID: "c1", Name: "slow_tool", ArgumentsJSON: `{}`}},
				})
			},
		}
		svc := NewStreamService(provider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, StreamConfig{
			Models:          testRouterConfig(),
			ToolWaitTimeout: 25 * time.Millisecond,
			SleepFunc:       noSleep,
		})
		err := svc.RunStream(
			context.Background(),
			domain.ChatStartRequest{Meta: validMeta(), Tier: domain.ModelTierBalanced, UserMessage: "wait"},
			func(_ domain.StreamEvent) error { return nil },
			func(ctx context.Context, _ []domain.ToolCall) ([]domain.ToolCallResult, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		)
		if !errors.Is(err, domain.ErrTimeout) {
			t.Fatalf("expected ErrTimeout on stalled tool wait, got %v", err)
		}
	})
}

func TestStreamChat_FirstEventTimeoutTriggersFallback(t *testing.T) {
	provider := &memory.FakeStreamingLLMProvider{
		Handler: func(_ int, req domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
			// Primary stalls silently until first-event watchdog cancels attemptCtx.
			if req.Model == "gemini-2.5-flash" {
				return domain.NewError(domain.ErrTimeout, "TIMEOUT", "hung")
			}
			// Fallback responds immediately.
			if err := onChunk(domain.StreamChunk{TextDelta: "fallback ok", FinishReason: "STOP"}); err != nil {
				return err
			}
			return nil
		},
	}
	// Real context-cancel hang test on primary model:
	hangProvider := &memory.FakeStreamingLLMProvider{
		Handler: func(_ int, req domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
			_ = provider
			if req.Model == "gemini-2.5-flash" {
				// Wait for watchdog cancellation
				time.Sleep(80 * time.Millisecond)
				return context.Canceled
			}
			return onChunk(domain.StreamChunk{TextDelta: "from fallback", FinishReason: "STOP"})
		},
	}

	svc := NewStreamService(hangProvider, nil, &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, StreamConfig{
		Models:            testRouterConfig(),
		MaxRetries:        1,
		FirstEventTimeout: 20 * time.Millisecond,
		SleepFunc:         noSleep,
	})

	var done *domain.StreamDoneResult
	err := svc.RunStream(
		context.Background(),
		domain.ChatStartRequest{Meta: validMeta(), Tier: domain.ModelTierBalanced, UserMessage: "hi"},
		func(ev domain.StreamEvent) error {
			if ev.Kind == domain.StreamEventDone {
				done = ev.Done
			}
			return nil
		},
		nil,
	)
	if err != nil {
		t.Fatalf("expected fallback after first-event timeout, got %v", err)
	}
	if done == nil || !done.UsedFallback || done.FullText != "from fallback" {
		t.Fatalf("unexpected fallback result: %+v", done)
	}
}
