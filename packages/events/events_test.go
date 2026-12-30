package events_test

import (
	"encoding/json"
	"testing"
	"time"

	"discareer.co.uk/events"
)

func TestNewEnvelope_RoundTripWithTraceCarrier(t *testing.T) {
	env, err := events.NewEnvelope(
		events.EventLoginOTPRequested,
		"req-123",
		events.LoginOTPRequested{
			Email:            "daniel@discareer.co.uk",
			OTPCode:          "654321",
			ExpiresInSeconds: 300,
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	events.TraceCarrier(env.Trace).Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}

	var out events.Envelope
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if out.EventID == "" || out.EventType != events.EventLoginOTPRequested || out.RequestID != "req-123" {
		t.Fatalf("unexpected envelope metadata: %+v", out)
	}
	if got := events.TraceCarrier(out.Trace).Get("traceparent"); got == "" {
		t.Fatalf("expected traceparent preserved in envelope.Trace")
	}

	var decoded events.LoginOTPRequested
	if err := json.Unmarshal(out.Payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded.Email != "daniel@discareer.co.uk" || decoded.OTPCode != "654321" || decoded.ExpiresInSeconds != 300 {
		t.Fatalf("unexpected payload: %+v", decoded)
	}
}

func TestUserDomainEvents_EnvelopeRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC)

	t.Run("user.deleted", func(t *testing.T) {
		env, err := events.NewEnvelope(events.EventUserDeleted, "req-del-1", events.UserDeleted{
			UserID:           42,
			FirebaseID:       "fb_42",
			Email:            "alex@discareer.co.uk",
			StripeCustomerID: "cus_123",
			DeletedAt:        now,
		})
		if err != nil {
			t.Fatalf("NewEnvelope error: %v", err)
		}
		raw, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out events.Envelope
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.EventType != events.EventUserDeleted {
			t.Fatalf("got eventType %q, want %q", out.EventType, events.EventUserDeleted)
		}
		var payload events.UserDeleted
		if err := json.Unmarshal(out.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.UserID != 42 || payload.FirebaseID != "fb_42" || payload.StripeCustomerID != "cus_123" || !payload.DeletedAt.Equal(now) {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("user.completion.updated", func(t *testing.T) {
		env, err := events.NewEnvelope(events.EventUserCompletionUpdated, "req-comp-1", events.UserCompletionUpdated{
			UserID:    7,
			Flag:      "has_applications",
			Completed: true,
		})
		if err != nil {
			t.Fatalf("NewEnvelope error: %v", err)
		}
		var payload events.UserCompletionUpdated
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if env.EventType != events.EventUserCompletionUpdated || payload.UserID != 7 || payload.Flag != "has_applications" || !payload.Completed {
			t.Fatalf("unexpected completion event: %+v / %+v", env, payload)
		}
	})
}
