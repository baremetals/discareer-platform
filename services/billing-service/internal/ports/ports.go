package ports

import (
	"context"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepository interface {
	GetActiveByUserID(ctx context.Context, userID int64) (*domain.Subscription, error)
	ListByUserID(ctx context.Context, userID int64) ([]domain.Subscription, error)
	GetByOriginalTxID(ctx context.Context, originalTxID string) (*domain.Subscription, error)
	Upsert(ctx context.Context, input domain.UpsertSubscriptionInput) (*domain.Subscription, error)
}

type UserClient interface {
	GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error)
	GetUserByID(ctx context.Context, userID int64) (*domain.UserRef, error)
	UpdateUserBilling(ctx context.Context, userID int64, subscriptionStatus, stripeCustomerID string) (*domain.UserRef, error)
	GetUserFeatureUsage(ctx context.Context, userID int64) (domain.FeatureUsage, error)
}

type StripeGateway interface {
	IsConfigured() bool
	GetOrCreateCustomer(ctx context.Context, user *domain.UserRef) (customerID string, created bool, err error)
	CreateCheckoutSession(ctx context.Context, customerID, firebaseID, priceID, successURL, cancelURL string) (string, error)
	CreatePortalSession(ctx context.Context, customerID, returnURL string) (string, error)
	ListPaidInvoices(ctx context.Context, customerID, planName string, limit int64) ([]domain.InvoiceItem, error)
	CancelActiveSubscriptions(ctx context.Context, customerID string) error
}

// FeatureUsageProvider supplies usage counts for features whose owning microservices
// are not yet migrated (e.g. application_hub, ai_chat_messages).
type FeatureUsageProvider interface {
	GetFeatureUsage(ctx context.Context, userID int64, featureName string) (int, error)
}

// CMSConfigProvider supplies dynamic tier entitlements and billing plan display names from CMS.
type CMSConfigProvider interface {
	GetTierFeatureRule(ctx context.Context, tier, featureKey string) (rule domain.FeatureRule, foundInCMS bool, cmsAvailable bool)
	GetBillingPlanDisplayName(ctx context.Context, planKey string) (string, bool)
}
