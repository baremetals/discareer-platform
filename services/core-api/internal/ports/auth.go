package ports

import (
	"context"
	"time"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/events"
)

type OTPStore interface {
	SetOTP(ctx context.Context, prefix, email, code string, ttl time.Duration) error
	VerifyAndConsumeOTP(ctx context.Context, prefix, email, code string, maxAttempts int) (bool, error)
	SavePending(ctx context.Context, prefix, email string, data domain.PendingAuth, ttl time.Duration) error
	GetPending(ctx context.Context, prefix, email string) (*domain.PendingAuth, error)
	DeletePending(ctx context.Context, prefix, email string) error
}

type AuthTokens struct {
	IDToken      string `json:"idToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    string `json:"expiresIn"`
}

// VerifiedIdentity holds claims cryptographically verified by Firebase Admin SDK.
type VerifiedIdentity struct {
	UID           string
	Email         string
	EmailVerified bool
	Provider      string
}

type IdentityProvider interface {
	GenerateEmailSignInLink(ctx context.Context, email, appType, code string) (string, error)
	VerifyIDToken(ctx context.Context, idToken string) (*VerifiedIdentity, error)
	EnsureUser(ctx context.Context, email, displayName string) (string, error)
	EnableUser(ctx context.Context, firebaseUID string) error
	DisableUser(ctx context.Context, firebaseUID string) error
	UpdateEmail(ctx context.Context, firebaseUID, newEmail string) error
	IssueDevIDToken(ctx context.Context, firebaseUID string) (*AuthTokens, error)
}

type EventPublisher interface {
	PublishLoginOTPRequested(ctx context.Context, evt events.LoginOTPRequested) error
	PublishUserRegistered(ctx context.Context, evt events.UserRegistered) error
	PublishUserDeleted(ctx context.Context, evt events.UserDeleted) error
	PublishLifecycleEmailRequested(ctx context.Context, evt events.LifecycleEmailRequested) error
}
