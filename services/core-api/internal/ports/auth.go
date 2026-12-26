package ports

import (
	"context"
	"time"
)

type OTPStore interface {
	Set(ctx context.Context, email string, code string, ttl time.Duration) error
	// VerifyAndConsume atomically validates the OTP, deletes it on success,
	// tracks failed attempts, and invalidates the OTP after maxAttempts failures.
	VerifyAndConsume(ctx context.Context, email string, code string, maxAttempts int) (bool, error)
}

type AuthTokens struct {
	IDToken      string `json:"idToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    string `json:"expiresIn"`
}

type TokenIssuer interface {
	IssueTokens(ctx context.Context, firebaseUID string) (*AuthTokens, error)
}

type EventPublisher interface {
	PublishLoginOTPRequested(ctx context.Context, email, code string, ttl time.Duration) error
}