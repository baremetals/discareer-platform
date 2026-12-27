package events_test

import (
	"encoding/json"
	"testing"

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
