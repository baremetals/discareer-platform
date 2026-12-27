package ports

import (
	"context"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepository interface {
	GetByID(ctx context.Context, id int64) (*domain.User, error)
	GetByEmail(ctx context.Context, email string) (*domain.User, error)
	GetByEmailIncludingDeleted(ctx context.Context, email string) (*domain.User, error)
	GetByFirebaseID(ctx context.Context, firebaseID string) (*domain.User, error)
	GetByStripeCustomerID(ctx context.Context, stripeCustomerID string) (*domain.User, error)
	Create(ctx context.Context, user *domain.User) (*domain.User, error)
	UpdateFirebaseID(ctx context.Context, userID int64, firebaseID string) error
	RestoreActive(ctx context.Context, userID int64) error
	ResetAndRestore(ctx context.Context, userID int64) error
}
