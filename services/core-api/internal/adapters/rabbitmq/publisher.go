package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/observability"
)

const publishTimeout = 2 * time.Second

type Publisher struct {
	mu      sync.Mutex
	amqpURL string
	conn    *amqp.Connection
	ch      *amqp.Channel
}

func NewPublisher(amqpURL string) (*Publisher, error) {
	p := &Publisher{amqpURL: amqpURL}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Publisher) connectLocked() error {
	if p.ch != nil {
		_ = p.ch.Close()
		p.ch = nil
	}
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}

	conn, err := amqp.Dial(p.amqpURL)
	if err != nil {
		return fmt.Errorf("dial rabbitmq: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("open rabbitmq channel: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("enable publisher confirms: %w", err)
	}
	if err := amqptopology.DeclareTopology(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return err
	}

	p.conn = conn
	p.ch = ch
	return nil
}

func (p *Publisher) ensureConnectedLocked() error {
	if p.conn != nil && !p.conn.IsClosed() && p.ch != nil && !p.ch.IsClosed() {
		return nil
	}
	return p.connectLocked()
}

func (p *Publisher) Ping(_ context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ensureConnectedLocked()
}

func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var errs []error
	if p.ch != nil {
		errs = append(errs, p.ch.Close())
		p.ch = nil
	}
	if p.conn != nil {
		errs = append(errs, p.conn.Close())
		p.conn = nil
	}
	return errors.Join(errs...)
}

func (p *Publisher) PublishLoginOTPRequested(ctx context.Context, evt events.LoginOTPRequested) error {
	return p.publish(ctx, events.EventLoginOTPRequested, evt)
}

func (p *Publisher) PublishUserRegistered(ctx context.Context, evt events.UserRegistered) error {
	return p.publish(ctx, events.EventUserRegistered, evt)
}

func (p *Publisher) PublishUserDeleted(ctx context.Context, evt events.UserDeleted) error {
	return p.publish(ctx, events.EventUserDeleted, evt)
}

func (p *Publisher) PublishLifecycleEmailRequested(ctx context.Context, evt events.LifecycleEmailRequested) error {
	return p.publish(ctx, events.EventLifecycleEmailRequested, evt)
}

func (p *Publisher) publish(ctx context.Context, eventType string, payload any) error {
	tracer := otel.Tracer("core-api/event-bus")
	ctx, span := tracer.Start(ctx, "eventbus.publish "+eventType,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", amqptopology.ExchangeName),
			attribute.String("messaging.rabbitmq.destination.routing_key", eventType),
		),
	)
	defer span.End()

	reqID := observability.RequestIDFromContext(ctx)
	env, err := events.NewEnvelope(eventType, reqID, payload)
	if err != nil {
		span.RecordError(err)
		return err
	}

	otel.GetTextMapPropagator().Inject(ctx, events.TraceCarrier(env.Trace))

	body, err := json.Marshal(env)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("marshal envelope: %w", err)
	}

	headers := amqp.Table{}
	for k, v := range env.Trace {
		headers[k] = v
	}
	if reqID != "" {
		headers["x-request-id"] = reqID
	}

	pubCtx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()

	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureConnectedLocked(); err != nil {
		span.RecordError(err)
		return fmt.Errorf("reconnect rabbitmq: %w", err)
	}

	conf, err := p.ch.PublishWithDeferredConfirmWithContext(
		pubCtx,
		amqptopology.ExchangeName,
		eventType,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    env.EventID,
			Timestamp:    env.OccurredAt,
			Headers:      headers,
			Body:         body,
		},
	)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("publish %s: %w", eventType, err)
	}

	confirmed, err := conf.WaitContext(pubCtx)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("await broker confirmation: %w", err)
	}
	if !confirmed {
		err = fmt.Errorf("broker nacked %s", eventType)
		span.RecordError(err)
		return err
	}
	return nil
}
