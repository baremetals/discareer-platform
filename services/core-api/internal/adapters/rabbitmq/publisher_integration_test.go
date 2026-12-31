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

	// Bind ephemeral verification queue for user.deleted (billing-service binds its own queue in 006)
	delQ, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatalf("declare temp user.deleted queue: %v", err)
	}
	if err := ch.QueueBind(delQ.Name, events.EventUserDeleted, amqptopology.ExchangeName, false, nil); err != nil {
		t.Fatalf("bind temp user.deleted queue: %v", err)
	}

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

	if err := pub.PublishLifecycleEmailRequested(ctx, events.LifecycleEmailRequested{
		Email:   "ada@discareer.co.uk",
		Name:    "Ada",
		Subject: "Your discareer account has been deleted",
	}); err != nil {
		t.Fatalf("PublishLifecycleEmailRequested failed: %v", err)
	}

	if err := pub.PublishUserDeleted(ctx, events.UserDeleted{
		UserID:           42,
		FirebaseID:       "fb_42",
		Email:            "ada@discareer.co.uk",
		StripeCustomerID: "cus_42",
		DeletedAt:        time.Now().UTC(),
	}); err != nil {
		t.Fatalf("PublishUserDeleted failed: %v", err)
	}

	assertQueueMsg := func(msgs <-chan amqp.Delivery, queue, wantEventType string) {
		t.Helper()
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

	otpMsgs, err := ch.Consume(amqptopology.QueueNotificationsOTP, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume otp: %v", err)
	}
	emailMsgs, err := ch.Consume(amqptopology.QueueNotificationsEmails, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume emails: %v", err)
	}
	delMsgs, err := ch.Consume(delQ.Name, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume user.deleted: %v", err)
	}

	assertQueueMsg(otpMsgs, amqptopology.QueueNotificationsOTP, events.EventLoginOTPRequested)
	assertQueueMsg(emailMsgs, amqptopology.QueueNotificationsEmails, events.EventUserRegistered)
	assertQueueMsg(emailMsgs, amqptopology.QueueNotificationsEmails, events.EventLifecycleEmailRequested)
	assertQueueMsg(delMsgs, delQ.Name, events.EventUserDeleted)
}
