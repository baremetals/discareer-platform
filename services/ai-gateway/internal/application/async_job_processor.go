package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/ai-gateway/internal/ports"
)

const (
	jobProcessingTTL = 90 * time.Second
	jobDoneTTL       = 24 * time.Hour
)

type AsyncJobProcessor struct {
	inference *InferenceService
	state     ports.JobStateStore
	publisher ports.AsyncResultPublisher
}

func NewAsyncJobProcessor(
	inference *InferenceService,
	state ports.JobStateStore,
	publisher ports.AsyncResultPublisher,
) *AsyncJobProcessor {
	return &AsyncJobProcessor{
		inference: inference,
		state:     state,
		publisher: publisher,
	}
}

// ProcessJob executes an async AI job using 2-phase Redis idempotency and non-blocking delay retries.
func (p *AsyncJobProcessor) ProcessJob(ctx context.Context, job domain.AsyncJobRequest) (domain.AsyncJobDisposition, error) {
	if job.Attempt <= 0 {
		job.Attempt = 1
	}

	if err := domain.ValidateAsyncJobRequest(job); err != nil {
		if strings.TrimSpace(job.CallerService) != "" && p.publisher != nil {
			_ = p.publisher.PublishFailed(ctx, domain.AsyncJobFailed{
				JobID:         job.JobID,
				CallerService: job.CallerService,
				TaskName:      job.TaskName,
				CorrelationID: job.CorrelationID,
				ErrorCode:     "INVALID_INPUT",
				ErrorMessage:  err.Error(),
				Retryable:     false,
				RequestID:     job.RequestID,
			})
		}
		return domain.DispositionDeadLetter, err
	}

	// Phase 1: Acquire exclusive "processing" lease before calling Gemini.
	if p.state != nil {
		acquired, existingState, err := p.state.AcquireProcessing(ctx, job.JobID, jobProcessingTTL)
		if err != nil {
			slog.Warn("ai job idempotency store unavailable; failing open", "job_id", job.JobID, "err", err)
		} else if !acquired {
			if existingState == "done" {
				// Already completed (terminal success or failure) -> skip duplicate billing.
				return domain.DispositionAck, nil
			}
			// Concurrent "processing" redelivery in flight -> delay via ai.jobs.retry WITHOUT incrementing Attempt.
			if p.publisher != nil {
				if pubErr := p.publisher.PublishDelayedRetry(ctx, job); pubErr != nil {
					return domain.DispositionDeadLetter, fmt.Errorf("delay concurrent redelivery: %w", pubErr)
				}
			}
			return domain.DispositionAck, nil
		}
	}

	meta := domain.CallerMetadata{
		CallerService: job.CallerService,
		TaskName:      job.TaskName,
		UserID:        job.UserID,
		Priority:      domain.PriorityBackground,
	}

	var (
		output       string
		modelUsed    string
		usage        domain.UsageMetadata
		usedFallback bool
		repaired     bool
		execErr      error
	)

	switch job.Mode {
	case "structured":
		res, err := p.inference.GenerateStructured(ctx, domain.GenerateStructuredRequest{
			Meta:              meta,
			Tier:              job.Tier,
			SystemInstruction: job.SystemInstruction,
			UserPrompt:        job.UserPrompt,
			Attachments:       job.Attachments,
			JSONSchema:        job.JSONSchema,
			Temperature:       job.Temperature,
			MaxOutputTokens:   job.MaxOutputTokens,
		})
		execErr = err
		if res != nil {
			output = res.JSONPayload
			modelUsed = res.ModelUsed
			usage = res.Usage
			usedFallback = res.UsedFallback
			repaired = res.Repaired
		}
	default:
		res, err := p.inference.GenerateText(ctx, domain.GenerateTextRequest{
			Meta:              meta,
			Tier:              job.Tier,
			SystemInstruction: job.SystemInstruction,
			UserPrompt:        job.UserPrompt,
			Attachments:       job.Attachments,
			Temperature:       job.Temperature,
			MaxOutputTokens:   job.MaxOutputTokens,
		})
		execErr = err
		if res != nil {
			output = res.Text
			modelUsed = res.ModelUsed
			usage = res.Usage
			usedFallback = res.UsedFallback
		}
	}

	if execErr == nil {
		if p.publisher != nil {
			if err := p.publisher.PublishCompleted(ctx, domain.AsyncJobCompleted{
				JobID:         job.JobID,
				CallerService: job.CallerService,
				TaskName:      job.TaskName,
				CorrelationID: job.CorrelationID,
				Output:        output,
				ModelUsed:     modelUsed,
				Usage:         usage,
				UsedFallback:  usedFallback,
				Repaired:      repaired,
				RequestID:     job.RequestID,
			}); err != nil {
				if p.state != nil {
					_ = p.state.Release(ctx, job.JobID)
				}
				return domain.DispositionDeadLetter, fmt.Errorf("publish ai.job.completed: %w", err)
			}
		}
		if p.state != nil {
			_ = p.state.MarkDone(ctx, job.JobID, jobDoneTTL)
		}
		return domain.DispositionAck, nil
	}

	// Transient failure -> release processing lock and route to non-blocking delay retry if attempts remain.
	if isTransientAsyncError(execErr) {
		if p.state != nil {
			_ = p.state.Release(ctx, job.JobID)
		}
		if job.Attempt < domain.MaxAsyncJobAttempts {
			nextJob := job
			nextJob.Attempt++
			if p.publisher != nil {
				if err := p.publisher.PublishDelayedRetry(ctx, nextJob); err != nil {
					return domain.DispositionDeadLetter, fmt.Errorf("publish delayed retry: %w", err)
				}
			}
			return domain.DispositionAck, nil
		}
	}

	// Permanent error or max retry attempts exhausted -> emit ai.job.failed.<caller>, mark done, send to DLQ.
	if p.publisher != nil {
		_ = p.publisher.PublishFailed(ctx, domain.AsyncJobFailed{
			JobID:         job.JobID,
			CallerService: job.CallerService,
			TaskName:      job.TaskName,
			CorrelationID: job.CorrelationID,
			ErrorCode:     asyncErrorCode(execErr),
			ErrorMessage:  execErr.Error(),
			Retryable:     false,
			RequestID:     job.RequestID,
		})
	}
	if p.state != nil {
		_ = p.state.MarkDone(ctx, job.JobID, jobDoneTTL)
	}
	return domain.DispositionDeadLetter, execErr
}

func isTransientAsyncError(err error) bool {
	return errors.Is(err, domain.ErrRateLimited) ||
		errors.Is(err, domain.ErrCircuitOpen) ||
		errors.Is(err, domain.ErrProviderUnavailable) ||
		errors.Is(err, domain.ErrTimeout)
}

func asyncErrorCode(err error) string {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		return "INVALID_INPUT"
	case errors.Is(err, domain.ErrSafetyBlocked):
		return "SAFETY_BLOCKED"
	case errors.Is(err, domain.ErrSchemaViolation):
		return "SCHEMA_VIOLATION"
	case errors.Is(err, domain.ErrRateLimited):
		return "RATE_LIMITED"
	case errors.Is(err, domain.ErrCircuitOpen):
		return "CIRCUIT_OPEN"
	case errors.Is(err, domain.ErrTimeout):
		return "TIMEOUT"
	default:
		return "PROVIDER_UNAVAILABLE"
	}
}
