package domain

import "errors"

var (
	ErrUserNotFound         = errors.New("user not found")
	ErrSubscriptionNotFound = errors.New("subscription not found")
)

type UserRef struct {
	ID                 int64
	FirebaseID         string
	Email              string
	StripeCustomerID   string
	SubscriptionStatus string
}

type Subscription struct {
	ID        string
	UserID    int64
	Plan      string // PRO_MONTHLY, PRO_ANNUAL, etc.
	Provider  string // STRIPE, APP_STORE, PLAY_STORE, LOCAL
	Status    string // ACTIVE, CANCELLED, EXPIRED
	ExpiresAt string
}

type SubscriptionStatusView struct {
	UserID       int64  `json:"userId"`
	Email        string `json:"email"`
	IsPro        bool   `json:"isPro"`
	Plan         string `json:"plan"`
	Provider     string `json:"provider"`
	Status       string `json:"status"`
	ExpiresAt    string `json:"expiresAt,omitempty"`
	ServedByPod  string `json:"servedByPod"`
	GrpcLatencyMs float64 `json:"grpcLatencyMs"`
}