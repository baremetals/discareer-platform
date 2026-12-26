package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
)

type fakeEmailSender struct {
	failTimes int32
	calls     atomic.Int32
	lastEmail domain.OTPEmail
}

func (f *fakeEmailSender) SendLoginOTP(_ context.Context, email domain.OTPEmail) error {
	n := f.calls.Add(1)
	f.lastEmail = email
	if n <= f.failTimes {
		return errors.New("temporary smtp timeout")
	}
	return nil
}

func mustEnvelope(t *testing.T, occurredAt time.Time, payload any) events.Envelope {
	t.Helper()
	env, err := events.NewEnvelope(events.EventLoginOTPRequested, "req-test", payload)
	if err != nil {
		t.Fatalf("new envelope: %v", err)
	}
	env.OccurredAt = occurredAt
	return env
}

func TestOTPHandler_SuccessAfterTransientRetries(t *testing.T) {
	sender := &fakeEmailSender{failTimes: 2} // Fails twice, succeeds on 3rd attempt
	handler := application.NewOTPNotificationHandler(sender).WithRetryBackoff(1 * time.Millisecond)

	env := mustEnvelope(t, time.Now().UTC(), events.LoginOTPRequested{
		Email:            "daniel@discareer.co.uk",
		OTPCode:          "123456",
		ExpiresInSeconds: 300,
	})

	if err := handler.Handle(context.Background(), env); err != nil {
		t.Fatalf("expected recovery on 3rd attempt, got %v", err)
	}
	if sender.calls.Load() != 3 || sender.lastEmail.OTPCode != "123456" {
		t.Fatalf("expected 3 attempts, got %d", sender.calls.Load())
	}
}

func TestOTPHandler_DeadLettersAfterMaxAttempts(t *testing.T) {
	sender := &fakeEmailSender{failTimes: 10}
	handler := application.NewOTPNotificationHandler(sender).WithRetryBackoff(1 * time.Millisecond)

	env := mustEnvelope(t, time.Now().UTC(), events.LoginOTPRequested{
		Email:            "daniel@discareer.co.uk",
		OTPCode:          "123456",
		ExpiresInSeconds: 300,
	})

	err := handler.Handle(context.Background(), env)
	if !errors.Is(err, domain.ErrPermanentFailure) {
		t.Fatalf("expected ErrPermanentFailure for DLQ routing, got %v", err)
	}
	if sender.calls.Load() != application.MaxDeliveryAttempts {
		t.Fatalf("expected %d attempts, got %d", application.MaxDeliveryAttempts, sender.calls.Load())
	}
}

func TestOTPHandler_DropsExpiredOTPWithoutEmailing(t *testing.T) {
	sender := &fakeEmailSender{}
	handler := application.NewOTPNotificationHandler(sender)

	env := mustEnvelope(t, time.Now().UTC().Add(-10*time.Minute), events.LoginOTPRequested{
		Email:            "daniel@discareer.co.uk",
		OTPCode:          "123456",
		ExpiresInSeconds: 300,
	})

	if err := handler.Handle(context.Background(), env); err != nil {
		t.Fatalf("expected expired OTP to be dropped cleanly (nil), got %v", err)
	}
	if sender.calls.Load() != 0 {
		t.Fatalf("expected 0 emails sent for expired OTP, got %d", sender.calls.Load())
	}
}

func TestOTPHandler_MalformedPayloadRoutesToDLQ(t *testing.T) {
	handler := application.NewOTPNotificationHandler(&fakeEmailSender{})
	env := events.Envelope{
		EventID:   "evt-bad",
		EventType: events.EventLoginOTPRequested,
		Payload:   json.RawMessage(`{"broken":true}`),
	}

	err := handler.Handle(context.Background(), env)
	if !errors.Is(err, domain.ErrPermanentFailure) {
		t.Fatalf("expected ErrPermanentFailure, got %v", err)
	}
}
