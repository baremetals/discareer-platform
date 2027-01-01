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
	GetMeWithDetails(ctx context.Context, firebaseID, deviceID string) (*domain.User, error)
	EnsureMasterProfile(ctx context.Context, user *domain.User) (int64, error)
	Create(ctx context.Context, user *domain.User) (*domain.User, error)
	UpdateFirebaseID(ctx context.Context, userID int64, firebaseID string) error
	UpdateUserAndSyncProfile(ctx context.Context, userID int64, patch domain.UserPatch, syncProfile bool, fullName, email, actor string, nowUnix int64) (*domain.User, error)
	SoftDelete(ctx context.Context, userID int64, deletedBy, actor string, nowUnix int64) error
	RestoreActive(ctx context.Context, userID int64) error
	ResetAndRestore(ctx context.Context, userID int64) error
	GetCompletionSummary(ctx context.Context, firebaseID string) (*domain.CompletionSummary, error)
	SetCompletionFlag(ctx context.Context, userID int64, flag string, completed bool, nowUnix int64) error
	UpdateBilling(ctx context.Context, userID int64, subscriptionStatus, stripeCustomerID, actor string, nowUnix int64) (*domain.User, error)
}

type UserDeviceRepository interface {
	UpsertDevice(ctx context.Context, userID int64, patch domain.DeviceSettingsPatch, actor string, nowUnix int64) (*domain.UserDevice, error)
}

type OnboardingPolicyProvider interface {
	ResolveOnboardingPolicy(ctx context.Context, channel string) domain.OnboardingPolicy
}
