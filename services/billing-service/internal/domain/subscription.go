package domain

import "errors"

var (
	ErrUserNotFound         = errors.New("user not found")
	ErrSubscriptionNotFound = errors.New("subscription not found")
	ErrUpstreamUnavailable  = errors.New("upstream user service unavailable")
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
	Plan      string
	Provider  string
	Status    string
	ExpiresAt string
}

type SubscriptionStatus struct {
	UserID    int64
	Email     string
	IsPro     bool
	Plan      string
	Provider  string
	Status    string
	ExpiresAt string
}
