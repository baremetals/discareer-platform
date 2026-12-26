package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

const (
	EventLoginOTPRequested = "auth.login_otp.requested"
)

// TraceCarrier adapts Envelope.Trace for OpenTelemetry W3C Inject/Extract
// across any message broker (RabbitMQ, AWS SQS, OCI Queue).
type TraceCarrier map[string]string

func (c TraceCarrier) Get(key string) string { return c[key] }
func (c TraceCarrier) Set(key, val string)   { c[key] = val }
func (c TraceCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// Envelope wraps every domain event with consistent metadata for tracing and idempotency.
type Envelope struct {
	EventID    string            `json:"eventId"`
	EventType  string            `json:"eventType"`
	OccurredAt time.Time         `json:"occurredAt"`
	RequestID  string            `json:"requestId,omitempty"`
	Trace      map[string]string `json:"trace,omitempty"`
	Payload    json.RawMessage   `json:"payload"`
}

type LoginOTPRequested struct {
	Email            string `json:"email"`
	OTPCode          string `json:"otpCode"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

func newEventID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func NewEnvelope(eventType, requestID string, payload any) (Envelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("marshal event payload: %w", err)
	}
	return Envelope{
		EventID:    newEventID(),
		EventType:  eventType,
		OccurredAt: time.Now().UTC(),
		RequestID:  requestID,
		Trace:      make(map[string]string),
		Payload:    raw,
	}, nil
}