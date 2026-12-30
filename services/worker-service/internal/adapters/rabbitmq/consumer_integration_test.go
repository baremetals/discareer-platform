//go:build integration

package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/testkit"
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

	// Wait for consumer to connect and declare topology.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if consumer.Ping(context.Background()) == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := consumer.Ping(context.Background()); err != nil {
		t.Fatalf("consumer failed to connect: %v", err)
	}

	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("dial publisher conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("open publisher channel: %v", err)
	}
	defer func() { _ = ch.Close() }()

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
