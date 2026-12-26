package domain

import "errors"

var ErrUserNotFound = errors.New("user not found")

type User struct {
	ID                 int64
	FirebaseID         string
	Email              string
	FirstName          string
	LastName           string
	StripeCustomerID   string
	SubscriptionStatus string // FREE, TRIAL, PRO, CANCELLED, EXPIRED
}