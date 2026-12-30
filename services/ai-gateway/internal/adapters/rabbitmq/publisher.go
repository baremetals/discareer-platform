package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
)

type Publisher struct {
	amqpURL string

	mu   sync.Mutex
	conn *amqp.Connection
	ch   *amqp.Channel
}

// NewPublisher creates a resilient RabbitMQ publisher that attempts an initial connection
// best-effort and connects lazily on publish so RabbitMQ restarts never crash sync gRPC startup.
func NewPublisher(amqpURL string) *Publisher {
	p := &Publisher{amqpURL: amqpURL}
	p.mu.Lock()
	if err := p.connectLocked(); err != nil {
		slog.Warn("rabbitmq publisher initial connect failed; will reconnect lazily on publish", "err", err)
	}
	p.mu.Unlock()
	return p
}

func (p *Publisher) closeLocked() {
	if p.ch != nil {
		_ = p.ch.Close()
		p.ch = nil
	}
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
}

func (p *Publisher) connectLocked() error {
	p.closeLocked()

	conn, err := amqp.Dial(p.amqpURL)
	if err != nil {
		return fmt.Errorf("dial rabbitmq publisher: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("open rabbitmq publish channel: %w", err)
	}
	if err := amqptopology.DeclareTopology(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("declare rabbitmq topology: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("enable publisher confirms: %w", err)
	}
	p.conn = conn
	p.ch = ch
	return nil
}

func (p *Publisher) ensureChannelLocked() error {
	if p.conn == nil || p.conn.IsClosed() || p.ch == nil || p.ch.IsClosed() {
		return p.connectLocked()
	}
	return nil
}

func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeLocked()
	return nil
}

func (p *Publisher) PublishCompleted(ctx context.Context, res domain.AsyncJobCompleted) error {
	rk := events.AIJobCompletedRoutingKey(res.CallerService)
	payload := events.AIJobCompletedPayload{
		JobID:         res.JobID,
		CallerService: res.CallerService,
		TaskName:      res.TaskName,
		CorrelationID: res.CorrelationID,
		Output:        res.Output,
		ModelUsed:     res.ModelUsed,
		InputTokens:   res.Usage.InputTokens,
		OutputTokens:  res.Usage.OutputTokens,
		TotalTokens:   res.Usage.TotalTokens,
		LatencyMs:     res.Usage.LatencyMs,
		UsedFallback:  res.UsedFallback,
		Repaired:      res.Repaired,
	}
	return p.publishEnvelope(ctx, amqptopology.ExchangeName, rk, rk, res.RequestID, payload)
}

func (p *Publisher) PublishFailed(ctx context.Context, failure domain.AsyncJobFailed) error {
	rk := events.AIJobFailedRoutingKey(failure.CallerService)
	payload := events.AIJobFailedPayload{
		JobID:         failure.JobID,
		CallerService: failure.CallerService,
		TaskName:      failure.TaskName,
		CorrelationID: failure.CorrelationID,
		ErrorCode:     failure.ErrorCode,
		ErrorMessage:  failure.ErrorMessage,
		Retryable:     failure.Retryable,
	}
	return p.publishEnvelope(ctx, amqptopology.ExchangeName, rk, rk, failure.RequestID, payload)
}

// PublishDelayedRetry routes directly to the AMQP default exchange ("") with routing key "ai.jobs.retry".
func (p *Publisher) PublishDelayedRetry(ctx context.Context, job domain.AsyncJobRequest) error {
	atts := make([]events.AIJobAttachment, 0, len(job.Attachments))
	for _, a := range job.Attachments {
		atts = append(atts, events.AIJobAttachment{Data: a.Data, MIMEType: a.MIMEType})
	}
	payload := events.AIJobRequestedPayload{
		JobID:             job.JobID,
		CallerService:     job.CallerService,
		TaskName:          job.TaskName,
		CorrelationID:     job.CorrelationID,
		UserID:            job.UserID,
		ModelTier:         string(job.Tier),
		Mode:              job.Mode,
		SystemInstruction: job.SystemInstruction,
		UserPrompt:        job.UserPrompt,
		JSONSchema:        job.JSONSchema,
		Attachments:       atts,
		Temperature:       job.Temperature,
		MaxOutputTokens:   job.MaxOutputTokens,
		Attempt:           job.Attempt,
	}
	return p.publishEnvelope(ctx, "", amqptopology.QueueAIJobsRetry, events.EventAIJobRequested, job.RequestID, payload)
}

func (p *Publisher) publishEnvelope(ctx context.Context, exchange, routingKey, eventType, requestID string, payload any) error {
	tr := otel.Tracer("discareer.ai-gateway.rabbitmq")
	pubCtx, span := tr.Start(ctx, "eventbus.publish "+routingKey,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", exchange),
			attribute.String("messaging.rabbitmq.destination.routing_key", routingKey),
		),
	)
	defer span.End()

	env, err := events.NewEnvelope(eventType, requestID, payload)
	if err != nil {
		return err
	}
	otel.GetTextMapPropagator().Inject(pubCtx, events.TraceCarrier(env.Trace))

	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensureChannelLocked(); err != nil {
		return err
	}

	pubTimeoutCtx, cancel := context.WithTimeout(pubCtx, 5*time.Second)
	defer cancel()

	conf, err := p.ch.PublishWithDeferredConfirmWithContext(pubTimeoutCtx, exchange, routingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    env.EventID,
		Timestamp:    env.OccurredAt,
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("publish amqp message: %w", err)
	}

	acked, err := conf.WaitContext(pubTimeoutCtx)
	if err != nil {
		return fmt.Errorf("wait rabbitmq publish confirm: %w", err)
	}
	if !acked {
		return errors.New("rabbitmq broker nacked publish confirm")
	}
	return nil
}
