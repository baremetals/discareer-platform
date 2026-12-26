package ports

import (
	"context"
	"time"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepository interface {
	GetByID(ctx context.Context, id int64) (*domain.User, error)
	GetByEmail(ctx context.Context, email string) (*domain.User, error)
	GetByFirebaseID(ctx context.Context, firebaseID string) (*domain.User, error)
	GetByStripeCustomerID(ctx context.Context, stripeCustomerID string) (*domain.User, error)
}

type OTPStore interface {
	Set(ctx context.Context, email string, code string, ttl time.Duration) error
	Get(ctx context.Context, email string) (string, error)
	Delete(ctx context.Context, email string) error
}

type AuthTokens struct {
	IDToken      string `json:"idToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    string `json:"expiresIn"`
}

type TokenIssuer interface {
	IssueTokens(ctx context.Context, firebaseUID string) (*AuthTokens, error)
}