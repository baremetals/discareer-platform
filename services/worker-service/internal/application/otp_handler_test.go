package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/adapters/memory"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
)

type fakeEmailSender struct {
	failTimes    int32
	calls        atomic.Int32
	welcomeCalls atomic.Int32
	lastEmail    domain.OTPEmail
}

func (f *fakeEmailSender) SendLoginOTP(_ context.Context, email domain.OTPEmail) error {
	n := f.calls.Add(1)
	f.lastEmail = email
	if n <= f.failTimes {
		return errors.New("temporary brevo timeout")
	}
	return nil
}

func (f *fakeEmailSender) SendWelcome(_ context.Context, _ domain.WelcomeEmail) error {
	f.welcomeCalls.Add(1)
	return nil
}

func (f *fakeEmailSender) SendLifecycle(_ context.Context, _ domain.LifecycleEmail) error {
	return nil
}

func mustEnvelope(t *testing.T, eventType string, occurredAt time.Time, payload any) events.Envelope {
	t.Helper()
	env, err := events.NewEnvelope(eventType, "req-test", payload)
	if err != nil {
		t.Fatalf("new envelope: %v", err)
	}
	env.OccurredAt = occurredAt
	return env
}

func TestOTPHandler_SuccessAfterTransientRetries(t *testing.T) {
	sender := &fakeEmailSender{failTimes: 2}
	handler := application.NewOTPNotificationHandler(sender).WithRetryBackoff(1 * time.Millisecond)

	env := mustEnvelope(t, events.EventLoginOTPRequested, time.Now().UTC(), events.LoginOTPRequested{
		Email:            "daniel@discareer.co.uk",
		FirstName:        "Daniel",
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

	env := mustEnvelope(t, events.EventLoginOTPRequested, time.Now().UTC(), events.LoginOTPRequested{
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

	env := mustEnvelope(t, events.EventLoginOTPRequested, time.Now().UTC().Add(-10*time.Minute), events.LoginOTPRequested{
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

func TestOTPHandler_DispatchesWelcomeEmail(t *testing.T) {
	sender := &fakeEmailSender{}
	handler := application.NewOTPNotificationHandler(sender)

	env := mustEnvelope(t, events.EventUserRegistered, time.Now().UTC(), events.UserRegistered{
		UserID:    42,
		Email:     "newuser@discareer.co.uk",
		FirstName: "Daniel",
	})

	if err := handler.Handle(context.Background(), env); err != nil {
		t.Fatalf("expected welcome email dispatched, got %v", err)
	}
	if sender.welcomeCalls.Load() != 1 {
		t.Fatalf("expected 1 welcome call, got %d", sender.welcomeCalls.Load())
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

func TestOTPHandler_WelcomeAlsoTriggersBestEffortInAppNotification(t *testing.T) {
	sender := &fakeEmailSender{}
	store := memory.NewNotificationStore()
	templates := memory.NewTemplateProvider()
	templates.Set("welcome_user", &domain.NotificationTemplate{
		Key:             "welcome_user",
		Type:            "system",
		Title:           "Welcome",
		MessageTemplate: "Hi {first_name}!",
	})
	inAppSvc := application.NewInAppNotificationService(store, templates)
	handler := application.NewOTPNotificationHandler(sender).WithInAppService(inAppSvc)

	env := mustEnvelope(t, events.EventUserRegistered, time.Now().UTC(), events.UserRegistered{
		UserID:     42,
		FirebaseID: "fb-uid-42",
		Email:      "newuser@discareer.co.uk",
		FirstName:  "Daniel",
	})

	if err := handler.Handle(context.Background(), env); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if sender.welcomeCalls.Load() != 1 {
		t.Fatalf("expected 1 welcome email, got %d", sender.welcomeCalls.Load())
	}
	doc, ok := store.Get("welcome-fb-uid-42")
	if !ok || doc.Message != "Hi Daniel!" {
		t.Fatalf("expected welcome in-app doc, got ok=%v doc=%+v", ok, doc)
	}

	// Even when Firestore fails, Welcome handler MUST still return nil so Welcome email isn't duplicated on retry.
	store.CreateErr = errors.New("firestore outage")
	env2 := mustEnvelope(t, events.EventUserRegistered, time.Now().UTC(), events.UserRegistered{
		UserID:     43,
		FirebaseID: "fb-uid-43",
		Email:      "other@discareer.co.uk",
		FirstName:  "Ada",
	})
	if err := handler.Handle(context.Background(), env2); err != nil {
		t.Fatalf("expected best-effort welcome in-app failure to still ACK (nil), got %v", err)
	}
}

func TestOTPHandler_InAppNotificationSingleAttemptNoDoubleRetry(t *testing.T) {
	store := memory.NewNotificationStore()
	store.CreateErr = errors.New("transient firestore 503")
	templates := memory.NewTemplateProvider()
	templates.Set("job_match", &domain.NotificationTemplate{
		Key:             "job_match",
		Type:            "job_match",
		Title:           "New Match",
		MessageTemplate: "Check out {role}",
	})
	inAppSvc := application.NewInAppNotificationService(store, templates)
	handler := application.NewOTPNotificationHandler(&fakeEmailSender{}).WithInAppService(inAppSvc)

	env := mustEnvelope(t, events.EventInAppNotificationRequested, time.Now().UTC(), events.InAppNotificationRequested{
		TemplateKey:         "job_match",
		RecipientFirebaseID: "fb-uid-99",
		Variables:           map[string]string{"role": "Go Engineer"},
	})

	err := handler.Handle(context.Background(), env)
	if !errors.Is(err, domain.ErrTransientFailure) {
		t.Fatalf("expected ErrTransientFailure for broker retry queue, got %v", err)
	}
	if store.CreateCalls() != 1 {
		t.Fatalf("expected exactly 1 attempt per delivery (zero double-retry), got %d", store.CreateCalls())
	}
}
