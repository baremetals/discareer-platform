//go:build integration

package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/testkit"
	"discareer.co.uk/worker-service/internal/domain"
)

func TestConsumer_RealRabbitMQDeliveryAndDLQRouting(t *testing.T) {
	amqpURL := testkit.StartRabbitMQ(t)

	consumer := NewConsumer(amqpURL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	received := make(chan events.Envelope, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = consumer.Start(ctx, func(_ context.Context, env events.Envelope) error {
			if env.EventType == events.EventLifecycleEmailRequested {
				return errors.New("permanent 4xx template error")
			}
			received <- env
			return nil
		})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = consumer.Close()
	}()

	waitForConsumerConnected(t, consumer)

	conn, ch := dialTestChannel(t, amqpURL)
	defer func() { _ = ch.Close(); _ = conn.Close() }()

	pubRaw := func(routingKey string, body []byte) {
		t.Helper()
		if err := ch.PublishWithContext(context.Background(), amqptopology.ExchangeName, routingKey, false, false, amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Body:         body,
		}); err != nil {
			t.Fatalf("publish %s: %v", routingKey, err)
		}
	}

	// 1. Valid OTP event -> consumed & ACKed
	otpEnv, _ := events.NewEnvelope(events.EventLoginOTPRequested, "req-1", events.LoginOTPRequested{Email: "a@discareer.co.uk", OTPCode: "111222"})
	otpBytes, _ := json.Marshal(otpEnv)
	pubRaw(events.EventLoginOTPRequested, otpBytes)

	// 2. Valid registration event -> consumed & ACKed
	regEnv, _ := events.NewEnvelope(events.EventUserRegistered, "req-2", events.UserRegistered{UserID: 7, Email: "a@discareer.co.uk", FirstName: "Ada"})
	regBytes, _ := json.Marshal(regEnv)
	pubRaw(events.EventUserRegistered, regBytes)

	gotTypes := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case env := <-received:
			gotTypes[env.EventType] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for valid delivery %d", i+1)
		}
	}
	if !gotTypes[events.EventLoginOTPRequested] || !gotTypes[events.EventUserRegistered] {
		t.Fatalf("missing expected event types: %+v", gotTypes)
	}

	// 3. Malformed JSON on OTP queue -> Nacked to notifications.otp.dlq
	pubRaw(events.EventLoginOTPRequested, []byte(`{not-valid-json`))
	otpDLQ, err := ch.Consume(amqptopology.QueueNotificationsOTPDLQ, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume otp dlq: %v", err)
	}
	select {
	case d := <-otpDLQ:
		if string(d.Body) != `{not-valid-json` {
			t.Fatalf("unexpected otp dlq body: %s", string(d.Body))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for malformed message in notifications.otp.dlq")
	}

	// 4. Permanent handler error on emails queue -> Nacked to notifications.emails.dlq
	lcEnv, _ := events.NewEnvelope(events.EventLifecycleEmailRequested, "req-3", events.LifecycleEmailRequested{Email: "a@discareer.co.uk", Subject: "fail"})
	lcBytes, _ := json.Marshal(lcEnv)
	pubRaw(events.EventLifecycleEmailRequested, lcBytes)

	emailDLQ, err := ch.Consume(amqptopology.QueueNotificationsEmailsDLQ, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume emails dlq: %v", err)
	}
	select {
	case d := <-emailDLQ:
		var env events.Envelope
		if err := json.Unmarshal(d.Body, &env); err != nil || env.EventType != events.EventLifecycleEmailRequested {
			t.Fatalf("unexpected emails dlq payload: %s err=%v", string(d.Body), err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for permanent error in notifications.emails.dlq")
	}
}

func TestConsumer_InAppNotificationsRetryDeadlineAndDLQ(t *testing.T) {
	amqpURL := testkit.StartRabbitMQ(t)

	consumer := NewConsumer(amqpURL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	attempts := make(map[string]int)
	timestamps := make(map[string][]time.Time)
	happyDone := make(chan struct{}, 1)
	retryDone := make(chan struct{}, 1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = consumer.Start(ctx, func(_ context.Context, env events.Envelope) error {
			if env.EventType != events.EventInAppNotificationRequested {
				return nil
			}
			var payload events.InAppNotificationRequested
			if err := json.Unmarshal(env.Payload, &payload); err != nil {
				return domain.ErrPermanentFailure
			}

			mu.Lock()
			attempts[payload.TemplateKey]++
			count := attempts[payload.TemplateKey]
			timestamps[payload.TemplateKey] = append(timestamps[payload.TemplateKey], time.Now())
			mu.Unlock()

			switch payload.TemplateKey {
			case "happy":
				happyDone <- struct{}{}
				return nil
			case "deadline_then_ok":
				if count == 1 {
					return context.DeadlineExceeded
				}
				retryDone <- struct{}{}
				return nil
			case "always_transient":
				return domain.ErrTransientFailure
			default:
				return nil
			}
		})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = consumer.Close()
	}()

	waitForConsumerConnected(t, consumer)

	conn, ch := dialTestChannel(t, amqpURL)
	defer func() { _ = ch.Close(); _ = conn.Close() }()

	inAppDLQ, err := ch.Consume(amqptopology.QueueNotificationsInAppDLQ, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume in_app dlq: %v", err)
	}

	pubInApp := func(body []byte) {
		t.Helper()
		if err := ch.PublishWithContext(context.Background(), amqptopology.ExchangeName, events.EventInAppNotificationRequested, false, false, amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Body:         body,
		}); err != nil {
			t.Fatalf("publish in_app: %v", err)
		}
	}

	// Publish all 4 scenarios up front so delayed .retry TTLs overlap in parallel.
	happyEnv, _ := events.NewEnvelope(events.EventInAppNotificationRequested, "req-inapp-1", events.InAppNotificationRequested{
		TemplateKey:         "happy",
		RecipientFirebaseID: "fb-1",
	})
	happyBytes, _ := json.Marshal(happyEnv)
	pubInApp(happyBytes)

	deadlineEnv, _ := events.NewEnvelope(events.EventInAppNotificationRequested, "req-inapp-2", events.InAppNotificationRequested{
		TemplateKey:         "deadline_then_ok",
		RecipientFirebaseID: "fb-2",
	})
	deadlineBytes, _ := json.Marshal(deadlineEnv)
	pubInApp(deadlineBytes)

	transientEnv, _ := events.NewEnvelope(events.EventInAppNotificationRequested, "req-inapp-3", events.InAppNotificationRequested{
		TemplateKey:         "always_transient",
		RecipientFirebaseID: "fb-3",
	})
	transientBytes, _ := json.Marshal(transientEnv)
	pubInApp(transientBytes)

	pubInApp([]byte(`{malformed-inapp-json`))

	// 1. Happy delivery completes immediately.
	select {
	case <-happyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for happy in-app notification delivery")
	}

	// 2. DeadlineExceeded routes through 5s .retry queue (no hot-loop requeue) and succeeds on attempt 2.
	select {
	case <-retryDone:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for deadline_then_ok retry delivery")
	}
	mu.Lock()
	dlTimes := append([]time.Time(nil), timestamps["deadline_then_ok"]...)
	mu.Unlock()
	if len(dlTimes) != 2 {
		t.Fatalf("expected 2 deliveries for deadline_then_ok, got %d", len(dlTimes))
	}
	if gap := dlTimes[1].Sub(dlTimes[0]); gap < 4*time.Second {
		t.Fatalf("expected >=4s delayed retry gap (no hot-loop), got %v", gap)
	}

	// 3 & 4. Expect BOTH malformed JSON and 3-retry-exhausted message in notifications.in_app.dlq.
	gotMalformed := false
	gotExhausted := false
	deadline := time.After(30 * time.Second)
	for !(gotMalformed && gotExhausted) {
		select {
		case d := <-inAppDLQ:
			if string(d.Body) == `{malformed-inapp-json` {
				gotMalformed = true
				continue
			}
			var env events.Envelope
			if err := json.Unmarshal(d.Body, &env); err == nil && env.RequestID == "req-inapp-3" {
				if retryCount := parseRetryAttempt(d.Headers); retryCount != maxInAppRetryAttempts {
					t.Fatalf("expected x-retry-attempt=%d on DLQ message, got %d (headers=%+v)", maxInAppRetryAttempts, retryCount, d.Headers)
				}
				gotExhausted = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for DLQ deliveries: malformed=%v exhausted=%v", gotMalformed, gotExhausted)
		}
	}

	mu.Lock()
	exhaustedAttempts := attempts["always_transient"]
	mu.Unlock()
	if exhaustedAttempts != maxInAppRetryAttempts+1 {
		t.Fatalf("expected %d total attempts (1 initial + %d retries), got %d", maxInAppRetryAttempts+1, maxInAppRetryAttempts, exhaustedAttempts)
	}
}

func waitForConsumerConnected(t *testing.T, consumer *Consumer) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if consumer.Ping(context.Background()) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := consumer.Ping(context.Background()); err != nil {
		t.Fatalf("consumer failed to connect: %v", err)
	}
}

func dialTestChannel(t *testing.T, amqpURL string) (*amqp.Connection, *amqp.Channel) {
	t.Helper()
	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("dial publisher conn: %v", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		t.Fatalf("open publisher channel: %v", err)
	}
	return conn, ch
}
