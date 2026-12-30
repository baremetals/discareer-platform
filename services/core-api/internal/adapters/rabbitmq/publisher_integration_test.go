//go:build integration

package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/testkit"
)

func TestPublisher_RealRabbitMQConfirmsAndTraceHeaders(t *testing.T) {
	amqpURL := testkit.StartRabbitMQ(t)

	otel.SetTextMapPropagator(propagation.TraceContext{})
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	}))

	pub, err := NewPublisher(amqpURL)
	if err != nil {
		t.Fatalf("NewPublisher failed: %v", err)
	}
	defer func() { _ = pub.Close() }()

	if err := pub.PublishLoginOTPRequested(ctx, events.LoginOTPRequested{
		Email:            "ada@discareer.co.uk",
		FirstName:        "Ada",
		OTPCode:          "123456",
		ExpiresInSeconds: 300,
	}); err != nil {
		t.Fatalf("PublishLoginOTPRequested failed: %v", err)
	}

	if err := pub.PublishUserRegistered(ctx, events.UserRegistered{
		UserID:    42,
		Email:     "ada@discareer.co.uk",
		FirstName: "Ada",
	}); err != nil {
		t.Fatalf("PublishUserRegistered failed: %v", err)
	}

	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("dial verify conn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("open verify channel: %v", err)
	}
	defer func() { _ = ch.Close() }()

	assertQueueMsg := func(queue, wantEventType string) {
		t.Helper()
		msgs, err := ch.Consume(queue, "", true, false, false, false, nil)
		if err != nil {
			t.Fatalf("consume %s: %v", queue, err)
		}
		select {
		case d := <-msgs:
			var env events.Envelope
			if err := json.Unmarshal(d.Body, &env); err != nil {
				t.Fatalf("unmarshal envelope: %v", err)
			}
			if env.EventType != wantEventType {
				t.Fatalf("queue %s: got eventType=%q, want %q", queue, env.EventType, wantEventType)
			}
			if env.Trace["traceparent"] == "" {
				t.Fatalf("queue %s: expected traceparent in envelope.Trace, got %+v", queue, env.Trace)
			}
			if d.Headers["traceparent"] == nil {
				t.Fatalf("queue %s: expected traceparent in AMQP headers", queue)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for message on %s", queue)
		}
	}

	assertQueueMsg(amqptopology.QueueNotificationsOTP, events.EventLoginOTPRequested)
	assertQueueMsg(amqptopology.QueueNotificationsEmails, events.EventUserRegistered)
}
