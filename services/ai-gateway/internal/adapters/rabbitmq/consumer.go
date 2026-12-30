package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
)

const (
	defaultPrefetch   = 2
	perMessageTimeout = 60 * time.Second
)

type Consumer struct {
	amqpURL     string
	prefetch    int
	consumerTag string

	mu   sync.Mutex
	conn *amqp.Connection
}

func NewConsumer(amqpURL string, prefetch int) *Consumer {
	if prefetch <= 0 {
		prefetch = defaultPrefetch
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "ai-gateway"
	}
	return &Consumer{
		amqpURL:     amqpURL,
		prefetch:    prefetch,
		consumerTag: host,
	}
}

func (c *Consumer) Ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil && !c.conn.IsClosed()
}

func (c *Consumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// Start runs a resilient auto-reconnecting consumer on ai.jobs until ctx is cancelled.
func (c *Consumer) Start(ctx context.Context, processor *application.AsyncJobProcessor) error {
	for {
		if ctx.Err() != nil {
			return nil
		}

		conn, err := amqp.Dial(c.amqpURL)
		if err != nil {
			slog.Error("ai-gateway rabbitmq connect failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}

		setupCh, err := conn.Channel()
		if err != nil {
			_ = conn.Close()
			slog.Error("ai-gateway rabbitmq setup channel failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		if err := amqptopology.DeclareTopology(setupCh); err != nil {
			_ = setupCh.Close()
			_ = conn.Close()
			slog.Error("ai-gateway declare topology failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		_ = setupCh.Close()

		c.mu.Lock()
		c.conn = conn
		c.mu.Unlock()

		c.consumeQueue(ctx, conn, amqptopology.QueueAIJobs, processor)
		_ = conn.Close()

		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("ai-gateway rabbitmq consumer session ended; reconnecting in 2s")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Consumer) consumeQueue(ctx context.Context, conn *amqp.Connection, queue string, processor *application.AsyncJobProcessor) {
	ch, err := conn.Channel()
	if err != nil {
		slog.Error("open ai.jobs channel failed", "err", err)
		return
	}
	defer ch.Close()

	if err := ch.Qos(c.prefetch, 0, false); err != nil {
		slog.Error("set ai.jobs qos failed", "err", err)
		return
	}

	tag := fmt.Sprintf("%s-%s", c.consumerTag, queue)
	deliveries, err := ch.Consume(queue, tag, false, false, false, false, nil)
	if err != nil {
		slog.Error("register ai.jobs consumer failed", "err", err)
		return
	}

	slog.Info("ai-gateway consuming queue", "queue", queue, "consumer_tag", tag, "prefetch", c.prefetch)
	var (
		wg   sync.WaitGroup
		chMu sync.Mutex
	)
	for {
		select {
		case <-ctx.Done():
			chMu.Lock()
			_ = ch.Cancel(tag, false)
			chMu.Unlock()
			wg.Wait()
			return
		case d, ok := <-deliveries:
			if !ok {
				wg.Wait()
				return
			}
			wg.Add(1)
			go func(del amqp.Delivery) {
				defer wg.Done()
				c.processDelivery(&chMu, del, processor)
			}(d)
		}
	}
}

func (c *Consumer) processDelivery(chMu *sync.Mutex, d amqp.Delivery, processor *application.AsyncJobProcessor) {
	ackFn := func() error {
		chMu.Lock()
		defer chMu.Unlock()
		return d.Ack(false)
	}
	nackFn := func(requeue bool) error {
		chMu.Lock()
		defer chMu.Unlock()
		return d.Nack(false, requeue)
	}

	var env events.Envelope
	if err := json.Unmarshal(d.Body, &env); err != nil {
		slog.Error("malformed ai.jobs envelope; routing to DLQ", "message_id", d.MessageId, "err", err)
		_ = nackFn(false)
		return
	}

	var payload events.AIJobRequestedPayload
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		slog.Error("malformed ai.jobs payload; routing to DLQ", "event_id", env.EventID, "err", err)
		_ = nackFn(false)
		return
	}

	parentCtx := otel.GetTextMapPropagator().Extract(context.Background(), events.TraceCarrier(env.Trace))
	msgCtx, cancel := context.WithTimeout(parentCtx, perMessageTimeout)
	defer cancel()

	tr := otel.Tracer("discareer.ai-gateway.rabbitmq")
	msgCtx, span := tr.Start(msgCtx, "ai.jobs.consume",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", amqptopology.QueueAIJobs),
			attribute.String("ai.job_id", payload.JobID),
			attribute.String("ai.caller_service", payload.CallerService),
			attribute.String("ai.task_name", payload.TaskName),
		),
	)
	defer span.End()

	atts := make([]domain.Attachment, 0, len(payload.Attachments))
	for _, a := range payload.Attachments {
		atts = append(atts, domain.Attachment{Data: a.Data, MIMEType: a.MIMEType})
	}

	job := domain.AsyncJobRequest{
		JobID:             payload.JobID,
		CallerService:     payload.CallerService,
		TaskName:          payload.TaskName,
		CorrelationID:     payload.CorrelationID,
		UserID:            payload.UserID,
		Tier:              domain.ModelTier(payload.ModelTier),
		Mode:              payload.Mode,
		SystemInstruction: payload.SystemInstruction,
		UserPrompt:        payload.UserPrompt,
		JSONSchema:        payload.JSONSchema,
		Attachments:       atts,
		Temperature:       payload.Temperature,
		MaxOutputTokens:   payload.MaxOutputTokens,
		Attempt:           payload.Attempt,
		RequestID:         env.RequestID,
	}

	disp, err := processor.ProcessJob(msgCtx, job)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			slog.Warn("ai job interrupted; requeueing", "job_id", payload.JobID, "err", err)
			_ = nackFn(true)
			return
		}
		slog.Warn("ai job processing ended with error",
			"job_id", payload.JobID,
			"caller_service", payload.CallerService,
			"task_name", payload.TaskName,
			"disposition", disp,
			"err", err,
		)
	}

	if disp == domain.DispositionDeadLetter {
		_ = nackFn(false)
		return
	}
	if ackErr := ackFn(); ackErr != nil {
		slog.Error("failed to ACK ai.jobs message", "job_id", payload.JobID, "err", ackErr)
	}
}
