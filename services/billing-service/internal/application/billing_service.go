package application

import (
	"context"
	"errors"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/billing-service/internal/ports"
)

type BillingService struct {
	subRepo    ports.SubscriptionRepository
	userClient ports.UserClient
}

func NewBillingService(subRepo ports.SubscriptionRepository, userClient ports.UserClient) *BillingService {
	return &BillingService{
		subRepo:    subRepo,
		userClient: userClient,
	}
}

func (s *BillingService) GetSubscriptionStatus(ctx context.Context, firebaseID string) (*domain.SubscriptionStatus, error) {
	user, err := s.userClient.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}

	sub, err := s.subRepo.GetActiveByUserID(ctx, user.ID)
	if err != nil && !errors.Is(err, domain.ErrSubscriptionNotFound) {
		return nil, err
	}

	if sub != nil {
		return &domain.SubscriptionStatus{
			UserID:    user.ID,
			Email:     user.Email,
			IsPro:     true,
			Plan:      sub.Plan,
			Provider:  sub.Provider,
			Status:    sub.Status,
			ExpiresAt: sub.ExpiresAt,
		}, nil
	}

	isPro := user.SubscriptionStatus == "PRO" || user.SubscriptionStatus == "TRIAL"
	provider := "NONE"
	plan := "FREE"
	if isPro {
		plan = "PRO"
		if user.StripeCustomerID != "" {
			provider = "STRIPE"
		} else {
			provider = "LOCAL"
		}
	}

	return &domain.SubscriptionStatus{
		UserID:   user.ID,
		Email:    user.Email,
		IsPro:    isPro,
		Plan:     plan,
		Provider: provider,
		Status:   user.SubscriptionStatus,
	}, nil
}
