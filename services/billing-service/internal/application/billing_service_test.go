package application_test

import (
	"context"
	"errors"
	"testing"

	"discareer.co.uk/billing-service/internal/adapters/memory"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
)

type fakeUserClient struct {
	users map[string]*domain.UserRef
}

func (f *fakeUserClient) GetUserByFirebaseID(_ context.Context, firebaseID string) (*domain.UserRef, error) {
	u, ok := f.users[firebaseID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	return u, nil
}

type emptySubRepo struct{}

func (emptySubRepo) GetActiveByUserID(_ context.Context, _ int64) (*domain.Subscription, error) {
	return nil, domain.ErrSubscriptionNotFound
}

func TestGetSubscriptionStatus_ActiveSubscriptionRecord(t *testing.T) {
	users := &fakeUserClient{
		users: map[string]*domain.UserRef{
			"fb_1": {ID: 1, FirebaseID: "fb_1", Email: "pro@discareer.co.uk", SubscriptionStatus: "PRO"},
		},
	}
	svc := application.NewBillingService(memory.NewSubscriptionRepo(), users)

	view, err := svc.GetSubscriptionStatus(context.Background(), "fb_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !view.IsPro || view.Plan != "PRO_MONTHLY" || view.Provider != "STRIPE" {
		t.Fatalf("unexpected view: %+v", view)
	}
}

func TestGetSubscriptionStatus_CrossPlatformProFallbacks(t *testing.T) {
	users := &fakeUserClient{
		users: map[string]*domain.UserRef{
			"fb_stripe": {ID: 10, FirebaseID: "fb_stripe", Email: "web@discareer.co.uk", StripeCustomerID: "cus_123", SubscriptionStatus: "PRO"},
			"fb_local":  {ID: 11, FirebaseID: "fb_local", Email: "grant@discareer.co.uk", SubscriptionStatus: "PRO"},
			"fb_free":   {ID: 12, FirebaseID: "fb_free", Email: "free@discareer.co.uk", SubscriptionStatus: "FREE"},
		},
	}
	svc := application.NewBillingService(emptySubRepo{}, users)

	// Web Stripe Pro fallback
	stripeView, err := svc.GetSubscriptionStatus(context.Background(), "fb_stripe")
	if err != nil || !stripeView.IsPro || stripeView.Provider != "STRIPE" {
		t.Fatalf("expected STRIPE fallback, got view=%+v err=%v", stripeView, err)
	}

	// Local grant Pro fallback
	localView, err := svc.GetSubscriptionStatus(context.Background(), "fb_local")
	if err != nil || !localView.IsPro || localView.Provider != "LOCAL" {
		t.Fatalf("expected LOCAL fallback, got view=%+v err=%v", localView, err)
	}

	// Free user
	freeView, err := svc.GetSubscriptionStatus(context.Background(), "fb_free")
	if err != nil || freeView.IsPro || freeView.Plan != "FREE" || freeView.Provider != "NONE" {
		t.Fatalf("expected FREE user, got view=%+v err=%v", freeView, err)
	}
}

func TestGetSubscriptionStatus_UserNotFound(t *testing.T) {
	svc := application.NewBillingService(emptySubRepo{}, &fakeUserClient{users: map[string]*domain.UserRef{}})

	_, err := svc.GetSubscriptionStatus(context.Background(), "missing")
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
}
