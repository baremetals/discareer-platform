package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
)

const completionMsgTimeout = 10 * time.Second

type CompletionEventHandler func(ctx context.Context, evt events.UserCompletionUpdated) error

// CompletionConsumer consumes user.completion.updated events lazily in the background
// with exponential reconnect, chMu channel serialization, detached msgCtx, and Wait() drain.
type CompletionConsumer struct {
	amqpURL string
	handler CompletionEventHandler

	chMu      sync.Mutex
	conn      *amqp.Connection
	ch        *amqp.Channel
	connected atomic.Bool
	wg        sync.WaitGroup
}

func NewCompletionConsumer(amqpURL string, handler CompletionEventHandler) *CompletionConsumer {
	return &CompletionConsumer{
		amqpURL: amqpURL,
		handler: handler,
	}
}

func (c *CompletionConsumer) Start(ctx context.Context) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.runLoop(ctx)
	}()
}

// Wait blocks until the background consumer loop and any in-flight message have drained cleanly.
func (c *CompletionConsumer) Wait() {
	c.wg.Wait()
}

func (c *CompletionConsumer) Ping(_ context.Context) error {
	if !c.connected.Load() {
		return errors.New("completion consumer disconnected")
	}
	return nil
}

func (c *CompletionConsumer) runLoop(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			c.closeResources()
			return
		}
		err := c.consumeSession(ctx)
		wasConnected := c.connected.Load()
		c.connected.Store(false)
		c.closeResources()

		if ctx.Err() != nil {
			return
		}
		if wasConnected {
			backoff = time.Second
		}
		if err != nil {
			slog.Warn("completion consumer session ended; reconnecting", "err", err, "backoff", backoff.String())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 10*time.Second {
			backoff = 10 * time.Second
		}
	}
}

func (c *CompletionConsumer) consumeSession(ctx context.Context) error {
	conn, err := amqp.Dial(c.amqpURL)
	if err != nil {
		return fmt.Errorf("dial rabbitmq: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("open channel: %w", err)
	}
	if err := amqptopology.DeclareTopology(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("declare topology: %w", err)
	}
	if err := ch.Qos(1, 0, false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("set qos: %w", err)
	}

	host, _ := os.Hostname()
	consumerTag := fmt.Sprintf("core-api-completion-%s", host)

	c.chMu.Lock()
	c.conn = conn
	c.ch = ch
	deliveries, err := ch.Consume(
		amqptopology.QueueCoreAPICompletionEvents,
		consumerTag,
		false, // manual ack
		false,
		false,
		false,
		nil,
	)
	c.chMu.Unlock()
	if err != nil {
		return fmt.Errorf("consume %s: %w", amqptopology.QueueCoreAPICompletionEvents, err)
	}

	c.connected.Store(true)
	connClosed := conn.NotifyClose(make(chan *amqp.Error, 1))

	for {
		select {
		case <-ctx.Done():
			c.chMu.Lock()
			if c.ch != nil && !c.ch.IsClosed() {
				_ = c.ch.Cancel(consumerTag, false)
			}
			c.chMu.Unlock()
			return nil
		case amqpErr := <-connClosed:
			if amqpErr != nil {
				return fmt.Errorf("rabbitmq connection closed: %w", amqpErr)
			}
			return errors.New("rabbitmq connection closed")
		case msg, ok := <-deliveries:
			if !ok {
				return errors.New("deliveries channel closed")
			}
			c.handleDelivery(ctx, msg)
		}
	}
}

func (c *CompletionConsumer) handleDelivery(parentCtx context.Context, msg amqp.Delivery) {
	msgCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), completionMsgTimeout)
	defer cancel()

	var env events.Envelope
	if err := json.Unmarshal(msg.Body, &env); err != nil {
		slog.Warn("malformed completion event envelope; routing to DLQ", "err", err)
		c.nack(msg, false)
		return
	}

	if len(env.Trace) > 0 {
		msgCtx = otel.GetTextMapPropagator().Extract(msgCtx, events.TraceCarrier(env.Trace))
	}

	tracer := otel.Tracer("core-api/completion-consumer")
	msgCtx, span := tracer.Start(msgCtx, "core-api.completion.consume",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", amqptopology.QueueCoreAPICompletionEvents),
			attribute.String("event.id", env.EventID),
			attribute.String("event.type", env.EventType),
			attribute.String("request.id", env.RequestID),
		),
	)
	defer span.End()

	var payload events.UserCompletionUpdated
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		slog.Warn("malformed completion event payload; routing to DLQ", "event_id", env.EventID, "err", err)
		span.RecordError(err)
		c.nack(msg, false)
		return
	}

	err := c.handler(msgCtx, payload)
	switch {
	case err == nil:
		c.ack(msg)
	case errors.Is(err, domain.ErrUserNotFound):
		// Deleted/nonexistent user is a permanent no-op; ack so it doesn't loop.
		slog.Info("completion event ignored for missing/deleted user", "user_id", payload.UserID, "flag", payload.Flag)
		c.ack(msg)
	case errors.Is(err, domain.ErrUnknownCompletionFlag), errors.Is(err, domain.ErrInvalidInput):
		slog.Warn("permanent completion event error; routing to DLQ", "user_id", payload.UserID, "flag", payload.Flag, "err", err)
		span.RecordError(err)
		c.nack(msg, false)
	default:
		slog.Error("transient error handling completion event; requeuing", "user_id", payload.UserID, "flag", payload.Flag, "err", err)
		span.RecordError(err)
		c.nack(msg, true)
	}
}

func (c *CompletionConsumer) ack(msg amqp.Delivery) {
	c.chMu.Lock()
	defer c.chMu.Unlock()
	if err := msg.Ack(false); err != nil {
		slog.Warn("failed to ack completion event", "err", err)
	}
}

func (c *CompletionConsumer) nack(msg amqp.Delivery, requeue bool) {
	c.chMu.Lock()
	defer c.chMu.Unlock()
	if err := msg.Nack(false, requeue); err != nil {
		slog.Warn("failed to nack completion event", "requeue", requeue, "err", err)
	}
}

func (c *CompletionConsumer) closeResources() {
	c.chMu.Lock()
	defer c.chMu.Unlock()
	if c.ch != nil {
		_ = c.ch.Close()
		c.ch = nil
	}
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}
