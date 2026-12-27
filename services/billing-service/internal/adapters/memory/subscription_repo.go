package memory

import (
	"context"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepo struct {
	subs []domain.Subscription
}

func NewSubscriptionRepo() *SubscriptionRepo {
	return &SubscriptionRepo{
		subs: []domain.Subscription{
			{
				ID:        "sub_demo_001",
				UserID:    1,
				Plan:      "PRO_MONTHLY",
				Provider:  "STRIPE",
				Status:    "ACTIVE",
				ExpiresAt: "2027-01-24T00:00:00Z",
			},
		},
	}
}

func (r *SubscriptionRepo) GetActiveByUserID(_ context.Context, userID int64) (*domain.Subscription, error) {
	for i := range r.subs {
		if r.subs[i].UserID == userID && r.subs[i].Status == "ACTIVE" {
			sub := r.subs[i]
			return &sub, nil
		}
	}
	return nil, domain.ErrSubscriptionNotFound
}
