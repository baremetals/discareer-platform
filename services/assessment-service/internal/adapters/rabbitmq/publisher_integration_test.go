//go:build integration

package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/observability"
	"discareer.co.uk/testkit"
)

func TestPublisher_RealRabbitMQTopologyConfirmsTraceAndBoundedPing(t *testing.T) {
	amqpURL := testkit.StartRabbitMQ(t)

	otel.SetTextMapPropagator(propagation.TraceContext{})
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/assessment/submit", nil).WithContext(ctx)
	req.Header.Set("X-Request-Id", "req-assess-001")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	rec := httptest.NewRecorder()
	var capturedCtx context.Context
	observability.HTTPMiddleware("assessment-service", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		capturedCtx = r.Context()
	})).ServeHTTP(rec, req)
	ctx = capturedCtx

	pub := NewPublisher(amqpURL)
	defer func() { _ = pub.Close() }()

	if err := pub.Ping(ctx); err != nil {
		t.Fatalf("Ping(ctx) on fresh broker failed: %v", err)
	}

	if err := pub.PublishUserCompletionUpdated(ctx, events.UserCompletionUpdated{
		UserID:    42,
		Flag:      "has_assessment",
		Completed: true,
	}); err != nil {
		t.Fatalf("PublishUserCompletionUpdated: %v", err)
	}

	if err := pub.PublishInAppNotificationRequested(ctx, events.InAppNotificationRequested{
		TemplateKey:         "assessment_completed",
		RecipientFirebaseID: "fb_42",
		Variables:           map[string]string{"first_name": "Ada"},
		RelatedItemID:       "sess-123",
		RelatedItemType:     "assessment",
		IdempotencyKey:      "assessment_completed:sess-123",
	}); err != nil {
		t.Fatalf("PublishInAppNotificationRequested: %v", err)
	}

	// Verify messages landed in the canonical topology queues declared by Publisher.
	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("verify dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("verify channel: %v", err)
	}
	defer func() { _ = ch.Close() }()

	compMsgs, err := ch.Consume(amqptopology.QueueCoreAPICompletionEvents, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume completion queue: %v", err)
	}
	inAppMsgs, err := ch.Consume(amqptopology.QueueNotificationsInApp, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume in_app queue: %v", err)
	}

	assertDelivery := func(msgs <-chan amqp.Delivery, queue, wantType string) {
		t.Helper()
		select {
		case d := <-msgs:
			if d.DeliveryMode != amqp.Persistent {
				t.Fatalf("queue %s: expected persistent DeliveryMode (%d), got %d", queue, amqp.Persistent, d.DeliveryMode)
			}
			var env events.Envelope
			if err := json.Unmarshal(d.Body, &env); err != nil {
				t.Fatalf("queue %s: unmarshal envelope: %v", queue, err)
			}
			if env.EventType != wantType {
				t.Fatalf("queue %s: got eventType=%q, want %q", queue, env.EventType, wantType)
			}
			if env.RequestID != "req-assess-001" {
				t.Fatalf("queue %s: got requestId=%q, want req-assess-001", queue, env.RequestID)
			}
			if env.Trace["traceparent"] == "" || d.Headers["traceparent"] == nil {
				t.Fatalf("queue %s: expected W3C traceparent in envelope & AMQP headers", queue)
			}
			if d.Headers["x-request-id"] != "req-assess-001" {
				t.Fatalf("queue %s: expected x-request-id header, got %v", queue, d.Headers["x-request-id"])
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for message on %s", queue)
		}
	}

	assertDelivery(compMsgs, amqptopology.QueueCoreAPICompletionEvents, events.EventUserCompletionUpdated)
	assertDelivery(inAppMsgs, amqptopology.QueueNotificationsInApp, events.EventInAppNotificationRequested)
}

func TestPublisher_BoundedPingOnUnreachableAndStalledHandshake(t *testing.T) {
	t.Run("unreachable local port fails promptly", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := lis.Addr().String()
		_ = lis.Close() // closed port guarantees immediate connection refused

		pub := NewPublisher(fmt.Sprintf("amqp://guest:guest@%s/", addr))
		defer func() { _ = pub.Close() }()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()

		if err := pub.Ping(ctx); err == nil {
			t.Fatalf("expected Ping error on closed port")
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Ping took too long on closed port: %v", elapsed)
		}
	})

	t.Run("stalled post-TCP AMQP handshake honors Ping(ctx) deadline (Appraisal NIT #13)", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer func() { _ = lis.Close() }()

		// Accept TCP connection and stall forever without speaking AMQP.
		accepted := make(chan net.Conn, 1)
		go func() {
			c, err := lis.Accept()
			if err == nil {
				accepted <- c
			}
		}()
		defer func() {
			select {
			case c := <-accepted:
				_ = c.Close()
			default:
			}
		}()

		pub := NewPublisher(fmt.Sprintf("amqp://guest:guest@%s/", lis.Addr().String()))
		defer func() { _ = pub.Close() }()

		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()

		if err := pub.Ping(ctx); err == nil {
			t.Fatalf("expected Ping error when AMQP handshake stalls")
		}
		if elapsed := time.Since(start); elapsed > 1200*time.Millisecond {
			t.Fatalf("Ping did not honor ctx deadline on stalled AMQP handshake: %v", elapsed)
		}
	})
}
