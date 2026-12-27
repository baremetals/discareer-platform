package ports

import (
	"context"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepository interface {
	GetActiveByUserID(ctx context.Context, userID int64) (*domain.Subscription, error)
}

type UserClient interface {
	GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error)
}
