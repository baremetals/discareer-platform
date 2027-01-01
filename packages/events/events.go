package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

const (
	EventLoginOTPRequested          = "auth.login_otp.requested"
	EventUserRegistered             = "auth.user.registered"
	EventLifecycleEmailRequested    = "notifications.lifecycle_email.requested"
	EventInAppNotificationRequested = "notifications.in_app.requested"
	EventUserDeleted                = "user.deleted"
	EventUserCompletionUpdated      = "user.completion.updated"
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
	FirstName        string `json:"firstName,omitempty"`
	OTPCode          string `json:"otpCode"`
	MagicLinkURL     string `json:"magicLinkUrl,omitempty"`
	Subject          string `json:"subject,omitempty"`
	ExpiresInSeconds int    `json:"expiresInSeconds"`
}

type UserRegistered struct {
	UserID         int64  `json:"userId"`
	FirebaseID     string `json:"firebaseId,omitempty"`
	Email          string `json:"email"`
	FirstName      string `json:"firstName"`
	TrialDays      int    `json:"trialDays,omitempty"`
	TrialProductID string `json:"trialProductId,omitempty"`
}

type InAppNotificationRequested struct {
	TemplateKey         string            `json:"templateKey"`
	RecipientFirebaseID string            `json:"recipientFirebaseId"`
	Variables           map[string]string `json:"variables,omitempty"`
	RelatedItemID       string            `json:"relatedItemId,omitempty"`
	RelatedItemType     string            `json:"relatedItemType,omitempty"`
	IdempotencyKey      string            `json:"idempotencyKey,omitempty"`
}

type LifecycleEmailRequested struct {
	Email      string `json:"email"`
	Name       string `json:"name"`
	Subject    string `json:"subject"`
	Title      string `json:"title"`
	Preheader  string `json:"preheader"`
	BodyText   string `json:"bodyText"`
	ButtonURL  string `json:"buttonUrl"`
	ButtonText string `json:"buttonText"`
}

type UserDeleted struct {
	UserID           int64     `json:"userId"`
	FirebaseID       string    `json:"firebaseId"`
	Email            string    `json:"email"`
	StripeCustomerID string    `json:"stripeCustomerId,omitempty"`
	DeletedAt        time.Time `json:"deletedAt"`
}

type UserCompletionUpdated struct {
	UserID    int64  `json:"userId"`
	Flag      string `json:"flag"`
	Completed bool   `json:"completed"`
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
