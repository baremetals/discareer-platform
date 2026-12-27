package memory

import (
	"context"
	"strings"
	"sync"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	mu     sync.Mutex
	nextID int64
	users  []domain.User
}

func NewUserRepo() *UserRepo {
	return &UserRepo{
		nextID: 3,
		users: []domain.User{
			{
				ID:                 1,
				FirebaseID:         "fb_uid_1",
				Email:              "daniel@discareer.co.uk",
				FirstName:          "Daniel",
				LastName:           "Asante",
				Status:             domain.UserStatusActive,
				Role:               "user",
				Provider:           domain.ProviderEmail,
				AcceptedTerms:      true,
				StripeCustomerID:   "cus_test_1",
				SubscriptionStatus: "PRO",
			},
			{
				ID:                 2,
				FirebaseID:         "fb_uid_2",
				Email:              "free.user@discareer.co.uk",
				FirstName:          "Alex",
				LastName:           "Taylor",
				Status:             domain.UserStatusActive,
				Role:               "user",
				Provider:           domain.ProviderEmail,
				AcceptedTerms:      true,
				StripeCustomerID:   "",
				SubscriptionStatus: "FREE",
			},
		},
	}
}

func (r *UserRepo) Seed(u domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.ID == 0 {
		u.ID = r.nextID
		r.nextID++
	}
	r.users = append(r.users, u)
}

func (r *UserRepo) GetByID(_ context.Context, id int64) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].ID == id && r.users[i].DeletedAt == nil {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByEmail(_ context.Context, email string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(email))
	for i := range r.users {
		if strings.ToLower(r.users[i].Email) == norm && r.users[i].DeletedAt == nil {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByEmailIncludingDeleted(_ context.Context, email string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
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
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].FirebaseID == firebaseID && r.users[i].DeletedAt == nil {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByStripeCustomerID(_ context.Context, stripeID string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].StripeCustomerID == stripeID && r.users[i].DeletedAt == nil {
			u := r.users[i]
			return &u, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) Create(_ context.Context, user *domain.User) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(user.Email))
	for i := range r.users {
		if strings.ToLower(r.users[i].Email) == norm {
			return nil, domain.ErrUserAlreadyExists
		}
	}
	created := *user
	created.ID = r.nextID
	r.nextID++
	if created.Status == "" {
		created.Status = domain.UserStatusActive
	}
	if created.Role == "" {
		created.Role = "user"
	}
	if created.SubscriptionStatus == "" {
		created.SubscriptionStatus = "FREE"
	}
	r.users = append(r.users, created)
	return &created, nil
}

func (r *UserRepo) UpdateFirebaseID(_ context.Context, userID int64, firebaseID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].ID == userID {
			r.users[i].FirebaseID = firebaseID
			return nil
		}
	}
	return domain.ErrUserNotFound
}

func (r *UserRepo) RestoreActive(_ context.Context, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].ID == userID {
			r.users[i].Status = domain.UserStatusActive
			r.users[i].DeletedAt = nil
			r.users[i].DeletedBy = ""
			return nil
		}
	}
	return domain.ErrUserNotFound
}

func (r *UserRepo) ResetAndRestore(_ context.Context, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].ID == userID {
			r.users[i].Status = domain.UserStatusActive
			r.users[i].SubscriptionStatus = "FREE"
			r.users[i].StripeCustomerID = ""
			r.users[i].DeletedAt = nil
			r.users[i].DeletedBy = ""
			return nil
		}
	}
	return domain.ErrUserNotFound
}
