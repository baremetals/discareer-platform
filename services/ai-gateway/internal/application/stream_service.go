package application

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/ai-gateway/internal/ports"
)

const (
	defaultHistoryMaxTurns   = 14
	defaultHistoryMaxChars   = 16_000
	defaultToolWaitTimeout   = 15 * time.Second
	defaultFirstEventTimeout = 15 * time.Second
)

type StreamConfig struct {
	Models            domain.ModelRouterConfig
	MaxRetries        int
	BaseBackoff       time.Duration
	ToolWaitTimeout   time.Duration
	FirstEventTimeout time.Duration
	SleepFunc         func(ctx context.Context, d time.Duration) error
}

type ToolResultWaiter func(ctx context.Context, calls []domain.ToolCall) ([]domain.ToolCallResult, error)

type StreamService struct {
	provider  ports.StreamingLLMProvider
	validator ports.SchemaValidator
	limiter   ports.RateLimiter
	breaker   ports.CircuitBreaker
	metrics   ports.MetricsRecorder
	cfg       StreamConfig
}

func NewStreamService(
	provider ports.StreamingLLMProvider,
	validator ports.SchemaValidator,
	limiter ports.RateLimiter,
	breaker ports.CircuitBreaker,
	metrics ports.MetricsRecorder,
	cfg StreamConfig,
) *StreamService {
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = defaultMaxRetries
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = defaultBaseBackoff
	}
	if cfg.ToolWaitTimeout <= 0 {
		cfg.ToolWaitTimeout = defaultToolWaitTimeout
	}
	if cfg.FirstEventTimeout <= 0 {
		cfg.FirstEventTimeout = defaultFirstEventTimeout
	}
	if cfg.SleepFunc == nil {
		cfg.SleepFunc = defaultSleep
	}
	return &StreamService{
		provider:  provider,
		validator: validator,
		limiter:   limiter,
		breaker:   breaker,
		metrics:   metrics,
		cfg:       cfg,
	}
}

func (s *StreamService) RunStream(
	ctx context.Context,
	req domain.ChatStartRequest,
	emit func(domain.StreamEvent) error,
	awaitTools ToolResultWaiter,
) error {
	startedAt := time.Now()
	maxIters, err := domain.ValidateChatStartRequest(req)
	if err != nil {
		s.recordMetric(req.Meta, "", "invalid_input", domain.UsageMetadata{}, false)
		return err
	}
	if s.validator != nil {
		for _, td := range req.Tools {
			if strings.TrimSpace(td.ParametersJSONSchema) != "" {
				if err := s.validator.ValidateSchema(td.ParametersJSONSchema); err != nil {
					s.recordMetric(req.Meta, "", "invalid_input", domain.UsageMetadata{}, false)
					return err
				}
			}
		}
	}

	if s.limiter != nil {
		allowed, limErr := s.limiter.Allow(ctx, req.Meta.Priority)
		if (limErr != nil && !allowed) || !allowed {
			s.recordMetric(req.Meta, "", "rate_limited", domain.UsageMetadata{}, false)
			return domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", "global AI rate limit exceeded")
		}
	}

	chain, thinkingBudget, err := s.modelChainForTier(req.Tier)
	if err != nil {
		s.recordMetric(req.Meta, "", "invalid_input", domain.UsageMetadata{}, false)
		return err
	}

	contents := buildInitialConversation(req.History, req.UserMessage)

	var (
		fullText        strings.Builder
		executedTools   []string
		totalUsage      domain.UsageMetadata
		modelUsed       = chain[0]
		usedFallback    bool
		lastFinish      = "STOP"
		emittedAnyDelta bool
	)

	for iter := 0; iter < maxIters; iter++ {
		if err := emit(domain.StreamEvent{Kind: domain.StreamEventStatus, Stage: "thinking"}); err != nil {
			return err
		}

		turnParts, turnToolCalls, turnModel, turnFallback, turnFinish, turnUsage, streamErr := s.streamTurn(
			ctx,
			chain,
			thinkingBudget,
			req,
			contents,
			&emittedAnyDelta,
			func(delta string) error {
				fullText.WriteString(delta)
				return emit(domain.StreamEvent{Kind: domain.StreamEventDelta, TextDelta: delta})
			},
		)
		modelUsed = turnModel
		usedFallback = usedFallback || turnFallback
		if turnFinish != "" {
			lastFinish = turnFinish
		}
		totalUsage.InputTokens += turnUsage.InputTokens
		totalUsage.OutputTokens += turnUsage.OutputTokens
		totalUsage.TotalTokens += turnUsage.TotalTokens

		if streamErr != nil {
			totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
			s.recordMetric(req.Meta, modelUsed, errorStatusLabel(streamErr), totalUsage, usedFallback)
			return streamErr
		}

		if len(turnToolCalls) > 0 {
			if awaitTools == nil {
				err := domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "model requested tool calls but no tool handler is wired")
				s.recordMetric(req.Meta, modelUsed, "invalid_input", totalUsage, usedFallback)
				return err
			}

			toolNames := make([]string, 0, len(turnToolCalls))
			for i := range turnToolCalls {
				if strings.TrimSpace(turnToolCalls[i].ID) == "" {
					turnToolCalls[i].ID = fmt.Sprintf("call-%d-%d", iter, i)
				}
				toolNames = append(toolNames, turnToolCalls[i].Name)
				executedTools = append(executedTools, turnToolCalls[i].Name)
			}

			if err := emit(domain.StreamEvent{
				Kind:      domain.StreamEventStatus,
				Stage:     "tool_call",
				ToolNames: toolNames,
			}); err != nil {
				return err
			}
			if err := emit(domain.StreamEvent{
				Kind:      domain.StreamEventToolCallBatch,
				ToolCalls: turnToolCalls,
			}); err != nil {
				return err
			}

			waitCtx, cancelWait := context.WithTimeout(ctx, s.cfg.ToolWaitTimeout)
			results, waitErr := awaitTools(waitCtx, turnToolCalls)
			cancelWait()
			if waitErr != nil {
				if errors.Is(waitErr, context.DeadlineExceeded) || errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
					waitErr = domain.NewError(domain.ErrTimeout, "TIMEOUT", "timed out waiting for client tool result batch")
				}
				totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
				s.recordMetric(req.Meta, modelUsed, errorStatusLabel(waitErr), totalUsage, usedFallback)
				return waitErr
			}

			orderedResults, matchErr := matchToolBatchResults(turnToolCalls, results)
			if matchErr != nil {
				totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
				s.recordMetric(req.Meta, modelUsed, "invalid_input", totalUsage, usedFallback)
				return matchErr
			}

			// Preserve exact model turn parts (including opaque ThoughtSignature bytes) for Gemini multi-turn tool calls.
			contents = append(contents, domain.ConversationTurn{
				Role:  domain.ChatRoleModel,
				Parts: turnParts,
			})
			contents = append(contents, domain.ConversationTurn{
				Role:        domain.ChatRoleUser,
				ToolResults: orderedResults,
			})
			continue
		}

		// Final model turn (no tool calls) -> emit done.
		totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
		s.recordMetric(req.Meta, modelUsed, "ok", totalUsage, usedFallback)
		return emit(domain.StreamEvent{
			Kind: domain.StreamEventDone,
			Done: &domain.StreamDoneResult{
				FullText:      fullText.String(),
				Usage:         totalUsage,
				ModelUsed:     modelUsed,
				FinishReason:  lastFinish,
				ExecutedTools: executedTools,
				UsedFallback:  usedFallback,
			},
		})
	}

	// Exhausted max tool iterations without a final text turn.
	finalText := fullText.String()
	if strings.TrimSpace(finalText) == "" {
		finalText = "I reached the maximum number of tool steps for this request. Please try narrowing your question."
	}
	totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
	s.recordMetric(req.Meta, modelUsed, "max_tool_iterations", totalUsage, usedFallback)
	return emit(domain.StreamEvent{
		Kind: domain.StreamEventDone,
		Done: &domain.StreamDoneResult{
			FullText:      finalText,
			Usage:         totalUsage,
			ModelUsed:     modelUsed,
			FinishReason:  "MAX_TOOL_ITERATIONS",
			ExecutedTools: executedTools,
			UsedFallback:  usedFallback,
		},
	})
}

func (s *StreamService) streamTurn(
	ctx context.Context,
	chain []string,
	thinkingBudget *int32,
	startReq domain.ChatStartRequest,
	contents []domain.ConversationTurn,
	emittedAnyDelta *bool,
	onDelta func(string) error,
) ([]domain.ModelPart, []domain.ToolCall, string, bool, string, domain.UsageMetadata, error) {
	var (
		lastErr      error
		lastModel    = chain[0]
		openCircuits = 0
	)

	for idx, model := range chain {
		usedFallback := idx > 0
		lastModel = model

		if s.breaker != nil && !s.breaker.Allow(model) {
			openCircuits++
			if s.metrics != nil {
				s.metrics.RecordCircuitOpen(model)
			}
			lastErr = domain.NewError(domain.ErrCircuitOpen, "CIRCUIT_OPEN", fmt.Sprintf("circuit breaker open for model %s", model))
			continue
		}

		req := domain.StreamTurnRequest{
			Model:             model,
			SystemInstruction: startReq.SystemInstruction,
			Contents:          contents,
			Tools:             startReq.Tools,
			Temperature:       startReq.Temperature,
			MaxOutputTokens:   startReq.MaxOutputTokens,
			ThinkingBudget:    thinkingBudget,
		}

		for attempt := 0; attempt < s.cfg.MaxRetries; attempt++ {
			var (
				turnParts     []domain.ModelPart
				turnToolCalls []domain.ToolCall
				turnFinish    string
				turnUsage     domain.UsageMetadata
			)

			attemptCtx, attemptCancel := context.WithCancel(ctx)
			var (
				firstEventTimedOut atomic.Bool
				stopWatchdogOnce   sync.Once
			)
			watchdog := time.AfterFunc(s.cfg.FirstEventTimeout, func() {
				firstEventTimedOut.Store(true)
				attemptCancel()
			})

			err := s.provider.GenerateStream(attemptCtx, req, func(chunk domain.StreamChunk) error {
				stopWatchdogOnce.Do(func() { watchdog.Stop() })
				if chunk.Usage != nil {
					turnUsage = *chunk.Usage
				}
				if chunk.FinishReason != "" {
					turnFinish = chunk.FinishReason
				}
				if chunk.ModelPart != nil {
					turnParts = append(turnParts, *chunk.ModelPart)
					if chunk.ModelPart.FunctionCall != nil {
						turnToolCalls = append(turnToolCalls, *chunk.ModelPart.FunctionCall)
					}
				}
				if chunk.TextDelta != "" {
					*emittedAnyDelta = true
					return onDelta(chunk.TextDelta)
				}
				return nil
			})
			stopWatchdogOnce.Do(func() { watchdog.Stop() })
			attemptCancel()
			if err != nil && firstEventTimedOut.Load() && ctx.Err() == nil {
				err = domain.NewError(domain.ErrTimeout, "TIMEOUT", "timed out waiting for first stream event")
			}

			if err == nil {
				if s.breaker != nil {
					s.breaker.RecordSuccess(model)
				}
				return turnParts, turnToolCalls, model, usedFallback, turnFinish, turnUsage, nil
			}

			lastErr = err

			// STRICT MID-STREAM RULE: once ANY TextDelta was sent to the client, NEVER retry or fall back!
			if *emittedAnyDelta {
				if s.breaker != nil && !errors.Is(err, domain.ErrInvalidInput) && !errors.Is(err, domain.ErrSafetyBlocked) {
					s.breaker.RecordFailure(model)
				}
				return nil, nil, model, usedFallback, turnFinish, turnUsage, err
			}

			if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, domain.ErrSafetyBlocked) {
				return nil, nil, model, usedFallback, turnFinish, turnUsage, err
			}

			if errors.Is(err, domain.ErrModelNotFound) {
				break // move to next fallback model without tripping breaker
			}

			if !isRetryableError(err) || attempt == s.cfg.MaxRetries-1 {
				if s.breaker != nil {
					s.breaker.RecordFailure(model)
				}
				break
			}

			if ctx.Err() != nil {
				return nil, nil, model, usedFallback, turnFinish, turnUsage, domain.NewError(domain.ErrTimeout, "TIMEOUT", ctx.Err().Error())
			}
			maxDelay := s.cfg.BaseBackoff * time.Duration(1<<attempt)
			jitter := time.Duration(rand.Int64N(int64(maxDelay) + 1))
			if jitter < s.cfg.BaseBackoff/2 {
				jitter = s.cfg.BaseBackoff / 2
			}
			if sleepErr := s.cfg.SleepFunc(ctx, jitter); sleepErr != nil {
				return nil, nil, model, usedFallback, turnFinish, turnUsage, domain.NewError(domain.ErrTimeout, "TIMEOUT", sleepErr.Error())
			}
		}

		// If a delta was emitted, we already returned above; otherwise progress to fallback model if ctx still alive.
		if ctx.Err() != nil {
			return nil, nil, model, usedFallback, "", domain.UsageMetadata{}, domain.NewError(domain.ErrTimeout, "TIMEOUT", ctx.Err().Error())
		}
	}

	if openCircuits == len(chain) {
		return nil, nil, lastModel, len(chain) > 1, "", domain.UsageMetadata{}, domain.NewError(domain.ErrCircuitOpen, "CIRCUIT_OPEN", "all configured models have open circuit breakers")
	}
	return nil, nil, lastModel, len(chain) > 1, "", domain.UsageMetadata{}, lastErr
}

func buildInitialConversation(history []domain.ChatTurn, userMessage string) []domain.ConversationTurn {
	normalised := domain.NormaliseHistoryTurns(history, defaultHistoryMaxTurns, defaultHistoryMaxChars)
	turns := make([]domain.ConversationTurn, 0, len(normalised)+1)
	for _, h := range normalised {
		turns = append(turns, domain.ConversationTurn{
			Role:  h.Role,
			Parts: []domain.ModelPart{{Text: h.Content}},
		})
	}
	trimmedUser := strings.TrimSpace(userMessage)
	if len(turns) > 0 && turns[len(turns)-1].Role == domain.ChatRoleUser {
		turns[len(turns)-1].Parts = append(turns[len(turns)-1].Parts, domain.ModelPart{Text: trimmedUser})
	} else {
		turns = append(turns, domain.ConversationTurn{
			Role:  domain.ChatRoleUser,
			Parts: []domain.ModelPart{{Text: trimmedUser}},
		})
	}
	return turns
}

func matchToolBatchResults(expected []domain.ToolCall, got []domain.ToolCallResult) ([]domain.ToolCallResult, error) {
	if len(got) < len(expected) {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("expected %d tool results, received %d", len(expected), len(got)))
	}
	byID := make(map[string]domain.ToolCallResult, len(got))
	for _, r := range got {
		byID[r.CallID] = r
	}
	ordered := make([]domain.ToolCallResult, 0, len(expected))
	for _, call := range expected {
		res, ok := byID[call.ID]
		if !ok {
			return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("missing tool result for call_id %q (%s)", call.ID, call.Name))
		}
		if strings.TrimSpace(res.ToolName) == "" {
			res.ToolName = call.Name
		}
		ordered = append(ordered, res)
	}
	return ordered, nil
}

func (s *StreamService) modelChainForTier(tier domain.ModelTier) ([]string, *int32, error) {
	cfg, ok := s.cfg.Models[tier]
	if !ok || strings.TrimSpace(cfg.PrimaryModel) == "" {
		return nil, nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("no model configured for tier %q", tier))
	}
	chain := []string{strings.TrimSpace(cfg.PrimaryModel)}
	fb := strings.TrimSpace(cfg.FallbackModel)
	if fb != "" && fb != chain[0] {
		chain = append(chain, fb)
	}
	return chain, cfg.ThinkingBudget, nil
}

func (s *StreamService) recordMetric(meta domain.CallerMetadata, model, status string, usage domain.UsageMetadata, usedFallback bool) {
	if s.metrics == nil {
		return
	}
	s.metrics.RecordRequest(meta.CallerService, meta.TaskName, model, status, usage, usedFallback)
}
