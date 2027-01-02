package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/observability"
)

const (
	dialTimeout    = 1500 * time.Millisecond
	publishTimeout = 2 * time.Second
)

var errPublisherClosed = errors.New("rabbitmq publisher closed")

// Publisher lazily connects to RabbitMQ with bounded TCP + AMQP handshake timeouts,
// declares the canonical topology on every connect/reconnect, and never holds p.mu
// across network I/O (Appraisal #4 & NIT #13).
//
// Strict lock order: dialSem (outer) -> mu (inner).
type Publisher struct {
	amqpURL string

	dialSem chan struct{} // capacity 1; serializes connect attempts without blocking ctx cancellation
	mu      sync.Mutex
	closed  bool
	conn    *amqp.Connection
	ch      *amqp.Channel
}

// NewPublisher creates a lazy RabbitMQ publisher. It does not fail process startup
// if RabbitMQ is temporarily unavailable; connections are established on first Ping or Publish.
func NewPublisher(amqpURL string) *Publisher {
	return &Publisher{
		amqpURL: amqpURL,
		dialSem: make(chan struct{}, 1),
	}
}

func (p *Publisher) getOrConnect(ctx context.Context) (*amqp.Channel, error) {
	if p == nil || p.amqpURL == "" {
		return nil, errors.New("rabbitmq url not configured")
	}

	// Fast path under short-held p.mu (no network I/O).
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errPublisherClosed
	}
	if p.conn != nil && !p.conn.IsClosed() && p.ch != nil && !p.ch.IsClosed() {
		ch := p.ch
		p.mu.Unlock()
		return ch, nil
	}
	p.mu.Unlock()

	// Acquire dial semaphore respecting caller ctx so Ping(ctx) returns promptly if cancelled.
	select {
	case p.dialSem <- struct{}{}:
		defer func() { <-p.dialSem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("await rabbitmq dial slot: %w", ctx.Err())
	}

	// Re-check after acquiring dialSem in case a concurrent caller already connected.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errPublisherClosed
	}
	if p.conn != nil && !p.conn.IsClosed() && p.ch != nil && !p.ch.IsClosed() {
		ch := p.ch
		p.mu.Unlock()
		return ch, nil
	}
	p.mu.Unlock()

	// Perform bounded dial + AMQP handshake + topology declaration with NO p.mu held.
	conn, ch, err := p.dialAndDeclare(ctx)
	if err != nil {
		return nil, err
	}

	// Swap connection/channel under short-held p.mu.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = ch.Close()
		_ = conn.Close()
		return nil, errPublisherClosed
	}
	oldCh := p.ch
	oldConn := p.conn
	p.conn = conn
	p.ch = ch
	p.mu.Unlock()

	if oldCh != nil {
		_ = oldCh.Close()
	}
	if oldConn != nil {
		_ = oldConn.Close()
	}

	return ch, nil
}

// dialAndDeclare bounds BOTH TCP connect AND post-TCP AMQP handshake/channel/topology setup
// to min(ctx deadline, dialTimeout) so a stalled broker can never hang /readyz or HTTP routes.
func (p *Publisher) dialAndDeclare(ctx context.Context) (*amqp.Connection, *amqp.Channel, error) {
	connectCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	var rawConn atomic.Pointer[net.Conn]
	done := make(chan struct{})
	watchdogDone := make(chan struct{})

	go func() {
		defer close(watchdogDone)
		select {
		case <-done:
		case <-connectCtx.Done():
			if cp := rawConn.Load(); cp != nil {
				_ = (*cp).Close()
			}
		}
	}()

	cfg := amqp.Config{
		Dial: func(network, addr string) (net.Conn, error) {
			d := &net.Dialer{Timeout: dialTimeout}
			c, err := d.DialContext(connectCtx, network, addr)
			if err != nil {
				return nil, err
			}
			rawConn.Store(&c)
			if connectCtx.Err() != nil {
				_ = c.Close()
				return nil, connectCtx.Err()
			}
			return c, nil
		},
	}

	finish := func() {
		close(done)
		<-watchdogDone
	}

	conn, err := amqp.DialConfig(p.amqpURL, cfg)
	if err != nil {
		finish()
		if connectCtx.Err() != nil {
			return nil, nil, fmt.Errorf("dial rabbitmq: %w", connectCtx.Err())
		}
		return nil, nil, fmt.Errorf("dial rabbitmq: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		finish()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("open rabbitmq channel: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		finish()
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("enable publisher confirms: %w", err)
	}
	if err := amqptopology.DeclareTopology(ch); err != nil {
		finish()
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, err
	}

	finish()
	if connectCtx.Err() != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("rabbitmq handshake expired: %w", connectCtx.Err())
	}
	return conn, ch, nil
}

// Ping verifies broker reachability respecting ctx cancellation and deadlines.
func (p *Publisher) Ping(ctx context.Context) error {
	_, err := p.getOrConnect(ctx)
	return err
}

// Close shuts down any active AMQP channel and connection.
func (p *Publisher) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.closed = true
	ch := p.ch
	conn := p.conn
	p.ch = nil
	p.conn = nil
	p.mu.Unlock()

	var errs []error
	if ch != nil {
		errs = append(errs, ch.Close())
	}
	if conn != nil {
		errs = append(errs, conn.Close())
	}
	return errors.Join(errs...)
}

func (p *Publisher) PublishUserCompletionUpdated(ctx context.Context, evt events.UserCompletionUpdated) error {
	return p.publish(ctx, events.EventUserCompletionUpdated, evt)
}

func (p *Publisher) PublishInAppNotificationRequested(ctx context.Context, evt events.InAppNotificationRequested) error {
	return p.publish(ctx, events.EventInAppNotificationRequested, evt)
}

func (p *Publisher) publish(ctx context.Context, eventType string, payload any) error {
	tracer := otel.Tracer("assessment-service/event-bus")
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

	ch, err := p.getOrConnect(pubCtx)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("connect rabbitmq: %w", err)
	}

	conf, err := ch.PublishWithDeferredConfirmWithContext(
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
