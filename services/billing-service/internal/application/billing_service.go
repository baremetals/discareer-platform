package application

import (
	"context"
	"errors"
	"os"
	"time"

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

func (s *BillingService) GetSubscriptionStatus(ctx context.Context, firebaseID string) (*domain.SubscriptionStatusView, error) {
	start := time.Now()
	user, err := s.userClient.GetUserByFirebaseID(ctx, firebaseID)
	grpcMs := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		return nil, err
	}

	sub, err := s.subRepo.GetActiveByUserID(ctx, user.ID)
	if err != nil && !errors.Is(err, domain.ErrSubscriptionNotFound) {
		return nil, err
	}

	host, _ := os.Hostname()
	isPro := user.SubscriptionStatus == "PRO" || user.SubscriptionStatus == "TRIAL"

	if sub != nil {
		return &domain.SubscriptionStatusView{
			UserID:        user.ID,
			Email:         user.Email,
			IsPro:         true,
			Plan:          sub.Plan,
			Provider:      sub.Provider,
			Status:        sub.Status,
			ExpiresAt:     sub.ExpiresAt,
			ServedByPod:   host,
			GrpcLatencyMs: grpcMs,
		}, nil
	}

	// Cross-platform Pro fallback (when Pro was granted via web/Stripe or local issuance)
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

	return &domain.SubscriptionStatusView{
		UserID:        user.ID,
		Email:         user.Email,
		IsPro:         isPro,
		Plan:          plan,
		Provider:      provider,
		Status:        user.SubscriptionStatus,
		ServedByPod:   host,
		GrpcLatencyMs: grpcMs,
	}, nil
}