package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	UserStatusActive  = "active"
	UserStatusBanned  = "banned"
	UserStatusDeleted = "deleted"

	ProviderEmail  = "system_email_firebase"
	ProviderGoogle = "google.com"
	ProviderApple  = "apple.com"

	OTPPrefixLogin        = "PendingLogin"
	OTPPrefixRegistration = "PendingRegistration"
	OTPPrefixRestore      = "PendingRestore"

	OTPResendAttemptLimit = 3
	OTPResendCooldown     = 60 * time.Second
	RestoreGraceWindow    = 90 * 24 * time.Hour
)

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrUserAlreadyExists  = errors.New("an account with this email already exists")
	ErrUserBanned         = errors.New("this account has been suspended")
	ErrProviderMismatch   = errors.New("account registered with a different sign-in provider")
	ErrAccountNotDeleted  = errors.New("account is not deleted")
	ErrInvalidOTP         = errors.New("verification code expired or invalid")
	ErrResendLimitReached = errors.New("too many resend attempts; please start again")
	ErrResendCooldown     = errors.New("please wait before requesting another code")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrForbidden          = errors.New("forbidden")
)

type ProviderMismatchError struct {
	ExpectedDisplay string
}

func (e ProviderMismatchError) Error() string {
	return fmt.Sprintf("This account was registered with %s. Please use that method to sign in.", e.ExpectedDisplay)
}

func (e ProviderMismatchError) Unwrap() error { return ErrProviderMismatch }

type ResendCooldownError struct {
	RemainingSeconds int
}

func (e ResendCooldownError) Error() string {
	return fmt.Sprintf("Please wait %d seconds before requesting another code.", e.RemainingSeconds)
}

func (e ResendCooldownError) Unwrap() error { return ErrResendCooldown }

type User struct {
	ID                 int64
	FirebaseID         string
	Email              string
	FirstName          string
	LastName           string
	Status             string
	Role               string
	Provider           string
	ProviderID         string
	AcceptedTerms      bool
	StripeCustomerID   string
	SubscriptionStatus string
	DeletedAt          *time.Time
	DeletedBy          string
}

type PendingAuth struct {
	Email         string    `json:"email"`
	FirstName     string    `json:"firstName,omitempty"`
	LastName      string    `json:"lastName,omitempty"`
	AcceptedTerms bool      `json:"acceptedTerms,omitempty"`
	AppType       string    `json:"appType,omitempty"`
	Channel       string    `json:"channel,omitempty"`
	Intent        string    `json:"intent,omitempty"`
	ResendCount   int       `json:"resendCount"`
	LastResendAt  time.Time `json:"lastResendAt,omitempty"`
}

// CheckCanAuthenticate enforces AuthPolicy rules (banned check + single-provider enforcement).
func CheckCanAuthenticate(user *User, attemptedProvider string) error {
	if user == nil {
		return ErrUserNotFound
	}
	if strings.EqualFold(user.Status, UserStatusBanned) {
		return ErrUserBanned
	}
	expected := user.Provider
	if expected == "" {
		expected = ProviderEmail
	}
	if expected != attemptedProvider {
		display := expected
		switch expected {
		case ProviderEmail:
			display = "Email"
		case ProviderGoogle:
			display = "Google"
		case ProviderApple:
			display = "Apple"
		}
		return ProviderMismatchError{ExpectedDisplay: display}
	}
	return nil
}

// CheckResendEligibility enforces max resend attempts and cooldown window.
func CheckResendEligibility(pending *PendingAuth, now time.Time) error {
	if pending.ResendCount >= OTPResendAttemptLimit {
		return ErrResendLimitReached
	}
	if !pending.LastResendAt.IsZero() {
		elapsed := now.Sub(pending.LastResendAt)
		if elapsed < OTPResendCooldown {
			remaining := int((OTPResendCooldown - elapsed).Seconds())
			if remaining < 1 {
				remaining = 1
			}
			return ResendCooldownError{RemainingSeconds: remaining}
		}
	}
	return nil
}
