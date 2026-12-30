package aiclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel"

	"discareer.co.uk/events"
	"discareer.co.uk/observability"
)

// EventPublisher decouples packages/aiclient from any specific message broker implementation.
type EventPublisher interface {
	Publish(ctx context.Context, routingKey string, env events.Envelope) error
}

type EnqueueJobRequest struct {
	JobID             string
	CallerService     string
	TaskName          string
	CorrelationID     string
	UserID            string
	Tier              ModelTier
	Mode              string // "text" | "structured"
	SystemInstruction string
	UserPrompt        string
	JSONSchema        string
	Attachments       []Attachment
	Temperature       *float32
	MaxOutputTokens   *int32
}

// EnqueueJob wraps an async AI job request in a W3C-traced events.Envelope and publishes
// it to ai.job.requested for durable background execution by services/ai-gateway.
func EnqueueJob(ctx context.Context, pub EventPublisher, req EnqueueJobRequest) (string, error) {
	if pub == nil {
		return "", fmt.Errorf("%w: event publisher is nil", ErrInvalidInput)
	}
	if strings.TrimSpace(req.CallerService) == "" || strings.TrimSpace(req.TaskName) == "" || strings.TrimSpace(req.CorrelationID) == "" {
		return "", fmt.Errorf("%w: caller_service, task_name, and correlation_id are required", ErrInvalidInput)
	}
	if req.Mode != "text" && req.Mode != "structured" {
		return "", fmt.Errorf("%w: mode must be 'text' or 'structured'", ErrInvalidInput)
	}

	totalAtt := 0
	atts := make([]events.AIJobAttachment, 0, len(req.Attachments))
	for _, a := range req.Attachments {
		totalAtt += len(a.Data)
		atts = append(atts, events.AIJobAttachment{Data: a.Data, MIMEType: a.MIMEType})
	}
	if totalAtt > events.MaxAsyncAttachmentBytes {
		return "", fmt.Errorf("%w: async attachments exceed %d byte limit", ErrInvalidInput, events.MaxAsyncAttachmentBytes)
	}

	jobID := strings.TrimSpace(req.JobID)
	if jobID == "" {
		jobID = newJobID()
	}

	payload := events.AIJobRequestedPayload{
		JobID:             jobID,
		CallerService:     req.CallerService,
		TaskName:          req.TaskName,
		CorrelationID:     req.CorrelationID,
		UserID:            req.UserID,
		ModelTier:         tierString(req.Tier),
		Mode:              req.Mode,
		SystemInstruction: req.SystemInstruction,
		UserPrompt:        req.UserPrompt,
		JSONSchema:        req.JSONSchema,
		Attachments:       atts,
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
		Attempt:           1,
	}

	env, err := events.NewEnvelope(events.EventAIJobRequested, observability.RequestIDFromContext(ctx), payload)
	if err != nil {
		return "", err
	}
	otel.GetTextMapPropagator().Inject(ctx, events.TraceCarrier(env.Trace))

	if err := pub.Publish(ctx, events.EventAIJobRequested, env); err != nil {
		return "", err
	}
	return jobID, nil
}

func tierString(t ModelTier) string {
	switch t {
	case TierFast:
		return "fast"
	case TierReasoning:
		return "reasoning"
	default:
		return "balanced"
	}
}

func newJobID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "aijob-" + hex.EncodeToString(b[:])
}
