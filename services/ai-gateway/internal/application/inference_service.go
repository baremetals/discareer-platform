package application

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/ai-gateway/internal/ports"
)

const (
	defaultMaxRetries        = 3
	defaultPerAttemptTimeout = 20 * time.Second
	defaultBaseBackoff       = 400 * time.Millisecond
)

type InferenceConfig struct {
	Models            domain.ModelRouterConfig
	MaxRetries        int
	PerAttemptTimeout time.Duration
	BaseBackoff       time.Duration
	SleepFunc         func(ctx context.Context, d time.Duration) error
}

type InferenceService struct {
	provider  ports.LLMProvider
	validator ports.SchemaValidator
	limiter   ports.RateLimiter
	breaker   ports.CircuitBreaker
	metrics   ports.MetricsRecorder
	cfg       InferenceConfig
}

func NewInferenceService(
	provider ports.LLMProvider,
	validator ports.SchemaValidator,
	limiter ports.RateLimiter,
	breaker ports.CircuitBreaker,
	metrics ports.MetricsRecorder,
	cfg InferenceConfig,
) *InferenceService {
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = defaultMaxRetries
	}
	if cfg.PerAttemptTimeout <= 0 {
		cfg.PerAttemptTimeout = defaultPerAttemptTimeout
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = defaultBaseBackoff
	}
	if cfg.SleepFunc == nil {
		cfg.SleepFunc = defaultSleep
	}
	return &InferenceService{
		provider:  provider,
		validator: validator,
		limiter:   limiter,
		breaker:   breaker,
		metrics:   metrics,
		cfg:       cfg,
	}
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *InferenceService) GenerateText(ctx context.Context, req domain.GenerateTextRequest) (*domain.GenerateTextResult, error) {
	startedAt := time.Now()
	if err := domain.ValidateTextRequest(req); err != nil {
		s.recordMetric(req.Meta, "", "invalid_input", domain.UsageMetadata{}, false)
		return nil, err
	}

	if err := s.checkRateLimit(ctx, req.Meta); err != nil {
		s.recordMetric(req.Meta, "", "rate_limited", domain.UsageMetadata{}, false)
		return nil, err
	}

	resp, modelUsed, usedFallback, err := s.executeWithFallback(ctx, req.Tier, domain.ProviderRequest{
		SystemInstruction: req.SystemInstruction,
		UserPrompt:        req.UserPrompt,
		Attachments:       req.Attachments,
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
	})
	if err != nil {
		s.recordMetric(req.Meta, modelUsed, errorStatusLabel(err), domain.UsageMetadata{LatencyMs: time.Since(startedAt).Milliseconds()}, usedFallback)
		return nil, err
	}

	visibleText := extractVisibleText(resp)
	if visibleText == "" {
		err := domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "model returned empty visible text")
		s.recordMetric(req.Meta, modelUsed, "empty_response", resp.Usage, usedFallback)
		return nil, err
	}

	usage := resp.Usage
	usage.LatencyMs = time.Since(startedAt).Milliseconds()
	s.recordMetric(req.Meta, modelUsed, "ok", usage, usedFallback)

	return &domain.GenerateTextResult{
		Text:         visibleText,
		Usage:        usage,
		ModelUsed:    modelUsed,
		FinishReason: resp.FinishReason,
		UsedFallback: usedFallback,
	}, nil
}

func (s *InferenceService) GenerateStructured(ctx context.Context, req domain.GenerateStructuredRequest) (*domain.GenerateStructuredResult, error) {
	startedAt := time.Now()
	if err := domain.ValidateStructuredRequest(req); err != nil {
		s.recordMetric(req.Meta, "", "invalid_input", domain.UsageMetadata{}, false)
		return nil, err
	}
	if s.validator != nil {
		if err := s.validator.ValidateSchema(req.JSONSchema); err != nil {
			s.recordMetric(req.Meta, "", "invalid_schema", domain.UsageMetadata{}, false)
			return nil, err
		}
	}

	if err := s.checkRateLimit(ctx, req.Meta); err != nil {
		s.recordMetric(req.Meta, "", "rate_limited", domain.UsageMetadata{}, false)
		return nil, err
	}

	resp, modelUsed, usedFallback, err := s.executeWithFallback(ctx, req.Tier, domain.ProviderRequest{
		SystemInstruction:  req.SystemInstruction,
		UserPrompt:         req.UserPrompt,
		Attachments:        req.Attachments,
		ResponseJSONSchema: req.JSONSchema,
		Temperature:        req.Temperature,
		MaxOutputTokens:    req.MaxOutputTokens,
	})
	if err != nil {
		s.recordMetric(req.Meta, modelUsed, errorStatusLabel(err), domain.UsageMetadata{LatencyMs: time.Since(startedAt).Milliseconds()}, usedFallback)
		return nil, err
	}

	totalUsage := resp.Usage
	payload := strings.TrimSpace(extractVisibleText(resp))
	repaired := false

	if s.validator != nil {
		if valErr := s.validator.ValidatePayload(req.JSONSchema, payload); valErr != nil {
			// Single deterministic auto-repair turn before returning ErrSchemaViolation.
			zeroTemp := float32(0.0)
			repairPrompt := fmt.Sprintf(
				"Your previous JSON output failed schema validation.\nValidation error: %s\n\nInvalid output:\n%s\n\nReturn ONLY a valid JSON document matching the required schema.",
				valErr.Error(),
				payload,
			)
			repairResp, repairModel, repairFallback, repairErr := s.executeWithFallback(ctx, req.Tier, domain.ProviderRequest{
				SystemInstruction:  req.SystemInstruction,
				UserPrompt:         repairPrompt,
				ResponseJSONSchema: req.JSONSchema,
				Temperature:        &zeroTemp,
				MaxOutputTokens:    req.MaxOutputTokens,
			})
			if repairErr != nil {
				totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
				s.recordMetric(req.Meta, modelUsed, "schema_violation", totalUsage, usedFallback)
				return nil, domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", fmt.Sprintf("schema validation failed and repair errored: %v", valErr))
			}

			totalUsage.InputTokens += repairResp.Usage.InputTokens
			totalUsage.OutputTokens += repairResp.Usage.OutputTokens
			totalUsage.TotalTokens += repairResp.Usage.TotalTokens
			modelUsed = repairModel
			usedFallback = usedFallback || repairFallback
			payload = strings.TrimSpace(extractVisibleText(repairResp))

			if secondErr := s.validator.ValidatePayload(req.JSONSchema, payload); secondErr != nil {
				totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
				s.recordMetric(req.Meta, modelUsed, "schema_violation", totalUsage, usedFallback)
				return nil, domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", secondErr.Error())
			}
			repaired = true
			resp = repairResp
		}
	}

	if payload == "" {
		totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
		s.recordMetric(req.Meta, modelUsed, "schema_violation", totalUsage, usedFallback)
		return nil, domain.NewError(domain.ErrSchemaViolation, "SCHEMA_VIOLATION", "model returned empty structured payload")
	}

	totalUsage.LatencyMs = time.Since(startedAt).Milliseconds()
	s.recordMetric(req.Meta, modelUsed, "ok", totalUsage, usedFallback)

	return &domain.GenerateStructuredResult{
		JSONPayload:  payload,
		Usage:        totalUsage,
		ModelUsed:    modelUsed,
		FinishReason: resp.FinishReason,
		UsedFallback: usedFallback,
		Repaired:     repaired,
	}, nil
}

func (s *InferenceService) checkRateLimit(ctx context.Context, meta domain.CallerMetadata) error {
	if s.limiter == nil {
		return nil
	}
	allowed, err := s.limiter.Allow(ctx, meta.Priority)
	if err != nil {
		// Limiter adapter handles fail-open; any returned error here still blocks safely if allowed==false.
		if !allowed {
			return domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", "global AI rate limit exceeded")
		}
		return nil
	}
	if !allowed {
		return domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", "global AI rate limit exceeded")
	}
	return nil
}

func (s *InferenceService) modelChainForTier(tier domain.ModelTier) ([]string, *int32, error) {
	cfg, ok := s.cfg.Models[tier]
	if !ok || strings.TrimSpace(cfg.PrimaryModel) == "" {
		return nil, nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("no model configured for tier %q", tier))
	}
	// Construct a fresh per-request slice so no model fallback can ever mutate shared config.
	chain := []string{strings.TrimSpace(cfg.PrimaryModel)}
	fb := strings.TrimSpace(cfg.FallbackModel)
	if fb != "" && fb != chain[0] {
		chain = append(chain, fb)
	}
	return chain, cfg.ThinkingBudget, nil
}

func (s *InferenceService) executeWithFallback(
	ctx context.Context,
	tier domain.ModelTier,
	baseReq domain.ProviderRequest,
) (*domain.ProviderResponse, string, bool, error) {
	chain, thinkingBudget, err := s.modelChainForTier(tier)
	if err != nil {
		return nil, "", false, err
	}

	var lastErr error
	lastModel := chain[0]
	openCircuits := 0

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

		req := baseReq
		req.Model = model
		req.ThinkingBudget = thinkingBudget

		resp, callErr := s.callWithRetries(ctx, req)
		if callErr == nil {
			if s.breaker != nil {
				s.breaker.RecordSuccess(model)
			}
			return resp, model, usedFallback, nil
		}

		lastErr = callErr

		// Never retry or fall back on caller validation errors or safety/recitation blocks.
		if errors.Is(callErr, domain.ErrInvalidInput) || errors.Is(callErr, domain.ErrSafetyBlocked) {
			return nil, model, usedFallback, callErr
		}

		// Model 404 progresses cleanly to the next fallback model without tripping the breaker.
		if errors.Is(callErr, domain.ErrModelNotFound) {
			continue
		}

		if s.breaker != nil {
			s.breaker.RecordFailure(model)
		}
		// Progress to fallback model on transient outage/429 if parent ctx is still alive.
		if ctx.Err() != nil {
			return nil, model, usedFallback, domain.NewError(domain.ErrTimeout, "TIMEOUT", ctx.Err().Error())
		}
	}

	if openCircuits == len(chain) {
		return nil, lastModel, len(chain) > 1, domain.NewError(domain.ErrCircuitOpen, "CIRCUIT_OPEN", "all configured models have open circuit breakers")
	}
	return nil, lastModel, len(chain) > 1, lastErr
}

func (s *InferenceService) callWithRetries(ctx context.Context, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
	var lastErr error
	for attempt := 0; attempt < s.cfg.MaxRetries; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, s.cfg.PerAttemptTimeout)
		resp, err := s.provider.Generate(attemptCtx, req)
		cancel()

		if err == nil {
			return resp, nil
		}
		lastErr = err

		if !isRetryableError(err) || attempt == s.cfg.MaxRetries-1 {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, domain.NewError(domain.ErrTimeout, "TIMEOUT", ctx.Err().Error())
		}

		maxDelay := s.cfg.BaseBackoff * time.Duration(1<<attempt)
		jitterDelay := time.Duration(rand.Int64N(int64(maxDelay) + 1))
		if jitterDelay < s.cfg.BaseBackoff/2 {
			jitterDelay = s.cfg.BaseBackoff / 2
		}
		if sleepErr := s.cfg.SleepFunc(ctx, jitterDelay); sleepErr != nil {
			return nil, domain.NewError(domain.ErrTimeout, "TIMEOUT", sleepErr.Error())
		}
	}
	return nil, lastErr
}

func isRetryableError(err error) bool {
	return errors.Is(err, domain.ErrRateLimited) ||
		errors.Is(err, domain.ErrProviderUnavailable) ||
		errors.Is(err, domain.ErrTimeout)
}

// extractVisibleText strips Gemini internal thinking parts so callers never receive thought traces.
func extractVisibleText(resp *domain.ProviderResponse) string {
	if resp == nil {
		return ""
	}
	if len(resp.Parts) > 0 {
		var b strings.Builder
		for _, p := range resp.Parts {
			if p.IsThought || p.Text == "" {
				continue
			}
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return resp.Text
}

func (s *InferenceService) recordMetric(meta domain.CallerMetadata, model, status string, usage domain.UsageMetadata, usedFallback bool) {
	if s.metrics == nil {
		return
	}
	s.metrics.RecordRequest(meta.CallerService, meta.TaskName, model, status, usage, usedFallback)
}

func errorStatusLabel(err error) string {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, domain.ErrSafetyBlocked):
		return "safety_blocked"
	case errors.Is(err, domain.ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, domain.ErrCircuitOpen):
		return "circuit_open"
	case errors.Is(err, domain.ErrTimeout):
		return "timeout"
	case errors.Is(err, domain.ErrSchemaViolation):
		return "schema_violation"
	default:
		return "provider_error"
	}
}
