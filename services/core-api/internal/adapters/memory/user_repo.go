package memory

import (
	"context"
	"strings"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	users []domain.User
}

func NewUserRepo() *UserRepo {
	return &UserRepo{
		users: []domain.User{
			{
				ID:                 1,
				FirebaseID:         "fb_uid_1",
				Email:              "daniel@discareer.co.uk",
				FirstName:          "Daniel",
				LastName:           "Asante",
				StripeCustomerID:   "cus_test_1",
				SubscriptionStatus: "PRO",
			},
			{
				ID:                 2,
				FirebaseID:         "fb_uid_2",
				Email:              "free.user@discareer.co.uk",
				FirstName:          "Alex",
				LastName:           "Taylor",
				StripeCustomerID:   "",
				SubscriptionStatus: "FREE",
			},
		},
	}
}

func (r *UserRepo) GetByID(_ context.Context, id int64) (*domain.User, error) {
	for i := range r.users {
		if r.users[i].ID == id {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByEmail(_ context.Context, email string) (*domain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	for i := range r.users {
		if strings.ToLower(r.users[i].Email) == norm {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByFirebaseID(_ context.Context, firebaseID string) (*domain.User, error) {
	for i := range r.users {
		if r.users[i].FirebaseID == firebaseID {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByStripeCustomerID(_ context.Context, stripeID string) (*domain.User, error) {
	for i := range r.users {
		if r.users[i].StripeCustomerID == stripeID {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}