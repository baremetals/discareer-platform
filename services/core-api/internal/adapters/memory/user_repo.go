package memory

import (
	"context"
	"strings"
	"sync"
	"time"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	mu             sync.Mutex
	users          []domain.User
	profiles       map[int64]*memProfile
	devices        map[int64]map[string]*domain.UserDevice
	profileHasCV   map[int64]bool
	nextID         int64
	nextProfileID  int64
	nextDeviceID   int64
	failSoftDelete error
	failUpdate     error
	failCompletion error
}

type memProfile struct {
	ID                  int64
	UserID              int64
	FullName            string
	Email               string
	ProfessionalSummary string
}

func NewUserRepo() *UserRepo {
	now := int64(1735516800)
	pid := int64(101)
	return &UserRepo{
		users: []domain.User{
			{
				ID:                  1,
				FirebaseID:          "fb_uid_1",
				Email:               "daniel@discareer.co.uk",
				FirstName:           "Daniel",
				LastName:            "Asante",
				Status:              domain.UserStatusActive,
				Role:                "user",
				Provider:            domain.ProviderEmail,
				AcceptedTerms:       true,
				StripeCustomerID:    "cus_seed_1",
				SubscriptionStatus:  "pro",
				SelectedCareerPaths: []string{},
				SelectedInterests:   []string{},
				UserMetadata:        map[string]any{},
				CreatedAt:           now,
				UpdatedAt:           now,
				ProfileID:           &pid,
			},
		},
		profiles: map[int64]*memProfile{
			1: {ID: 101, UserID: 1, FullName: "Daniel Asante", Email: "daniel@discareer.co.uk"},
		},
		devices:       map[int64]map[string]*domain.UserDevice{},
		profileHasCV:  map[int64]bool{},
		nextID:        2,
		nextProfileID: 102,
		nextDeviceID:  1,
	}
}

func (r *UserRepo) Seed(u domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.ID == 0 {
		u.ID = r.nextID
		r.nextID++
	} else if u.ID >= r.nextID {
		r.nextID = u.ID + 1
	}
	r.users = append(r.users, u)
}

func (r *UserRepo) SetFailSoftDelete(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failSoftDelete = err
}

func (r *UserRepo) SetFailUpdate(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failUpdate = err
}

func (r *UserRepo) SetProfileState(userID int64, summary string, hasCV bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.profiles[userID]
	if !ok {
		p = &memProfile{ID: r.nextProfileID, UserID: userID}
		r.nextProfileID++
		r.profiles[userID] = p
	}
	p.ProfessionalSummary = summary
	r.profileHasCV[userID] = hasCV
}

func (r *UserRepo) GetProfileSynced(userID int64) (fullName, email string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, exists := r.profiles[userID]
	if !exists {
		return "", "", false
	}
	return p.FullName, p.Email, true
}

func cloneUser(u domain.User) *domain.User {
	cp := u
	if u.SelectedCareerPaths != nil {
		cp.SelectedCareerPaths = append([]string(nil), u.SelectedCareerPaths...)
	}
	if u.SelectedInterests != nil {
		cp.SelectedInterests = append([]string(nil), u.SelectedInterests...)
	}
	if u.UserMetadata != nil {
		m := make(map[string]any, len(u.UserMetadata))
		for k, v := range u.UserMetadata {
			m[k] = v
		}
		cp.UserMetadata = m
	}
	if u.ProfileID != nil {
		pid := *u.ProfileID
		cp.ProfileID = &pid
	}
	if u.Device != nil {
		d := *u.Device
		cp.Device = &d
	}
	return &cp
}

func (r *UserRepo) GetByID(_ context.Context, id int64) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.users {
		if u.ID == id && u.DeletedAt == nil {
			return cloneUser(u), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByEmail(_ context.Context, email string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(email))
	for _, u := range r.users {
		if strings.EqualFold(u.Email, norm) && u.DeletedAt == nil {
			return cloneUser(u), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByEmailIncludingDeleted(_ context.Context, email string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(email))
	for _, u := range r.users {
		if strings.EqualFold(u.Email, norm) {
			return cloneUser(u), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByFirebaseID(_ context.Context, firebaseID string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.users {
		if u.FirebaseID == firebaseID && u.DeletedAt == nil {
			return cloneUser(u), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetByStripeCustomerID(_ context.Context, stripeCustomerID string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.users {
		if u.StripeCustomerID == stripeCustomerID && u.DeletedAt == nil {
			return cloneUser(u), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) GetMeWithDetails(_ context.Context, firebaseID, deviceID string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.users {
		if u.FirebaseID == firebaseID && u.DeletedAt == nil {
			cp := cloneUser(u)
			if p, ok := r.profiles[u.ID]; ok {
				pid := p.ID
				cp.ProfileID = &pid
			} else {
				cp.ProfileID = nil
			}
			if deviceID != "" {
				if devMap, ok := r.devices[u.ID]; ok {
					if dev, exists := devMap[deviceID]; exists {
						d := *dev
						cp.Device = &d
					}
				}
			}
			return cp, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) EnsureMasterProfile(_ context.Context, user *domain.User) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.profiles[user.ID]; ok {
		return p.ID, nil
	}
	pid := r.nextProfileID
	r.nextProfileID++
	r.profiles[user.ID] = &memProfile{
		ID:       pid,
		UserID:   user.ID,
		FullName: user.FullName(),
		Email:    user.Email,
	}
	return pid, nil
}

func (r *UserRepo) Create(_ context.Context, user *domain.User) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(user.Email))
	for _, existing := range r.users {
		if strings.EqualFold(existing.Email, norm) {
			return nil, domain.ErrUserAlreadyExists
		}
	}
	cp := *user
	cp.ID = r.nextID
	r.nextID++
	cp.Email = norm
	if cp.Status == "" {
		cp.Status = domain.UserStatusActive
	}
	if cp.Role == "" {
		cp.Role = "user"
	}
	if cp.Provider == "" {
		cp.Provider = domain.ProviderEmail
	}
	if cp.SubscriptionStatus == "" {
		cp.SubscriptionStatus = "free"
	}
	if cp.SelectedCareerPaths == nil {
		cp.SelectedCareerPaths = []string{}
	}
	if cp.SelectedInterests == nil {
		cp.SelectedInterests = []string{}
	}
	if cp.UserMetadata == nil {
		cp.UserMetadata = map[string]any{}
	}
	now := time.Now().UTC().Unix()
	if cp.CreatedAt == 0 {
		cp.CreatedAt = now
	}
	if cp.UpdatedAt == 0 {
		cp.UpdatedAt = now
	}
	r.users = append(r.users, cp)
	return cloneUser(cp), nil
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

func (r *UserRepo) UpdateUserAndSyncProfile(_ context.Context, userID int64, patch domain.UserPatch, syncProfile bool, fullName, email, _ string, nowUnix int64) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failUpdate != nil {
		return nil, r.failUpdate
	}
	for i := range r.users {
		if r.users[i].ID == userID && r.users[i].DeletedAt == nil {
			u := &r.users[i]
			if patch.Email != nil {
				u.Email = *patch.Email
			}
			if patch.FirstName != nil {
				u.FirstName = *patch.FirstName
			}
			if patch.LastName != nil {
				u.LastName = *patch.LastName
			}
			if patch.Avatar != nil {
				v := *patch.Avatar
				u.Avatar = &v
			}
			if patch.Bio != nil {
				v := *patch.Bio
				u.Bio = &v
			}
			if patch.HasTakenQuestionnaire != nil {
				u.HasTakenQuestionnaire = *patch.HasTakenQuestionnaire
			}
			if patch.HasUserOnboarded != nil {
				u.HasUserOnboarded = *patch.HasUserOnboarded
			}
			if patch.SelectedInterests != nil {
				u.SelectedInterests = append([]string(nil), (*patch.SelectedInterests)...)
			}
			if patch.SelectedCareerPaths != nil {
				u.SelectedCareerPaths = append([]string(nil), (*patch.SelectedCareerPaths)...)
			}
			u.UpdatedAt = nowUnix
			if syncProfile {
				if p, ok := r.profiles[userID]; ok {
					p.FullName = fullName
					p.Email = email
				}
			}
			cp := cloneUser(*u)
			if p, ok := r.profiles[userID]; ok {
				pid := p.ID
				cp.ProfileID = &pid
			}
			return cp, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) SoftDelete(_ context.Context, userID int64, deletedBy, _ string, nowUnix int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failSoftDelete != nil {
		return r.failSoftDelete
	}
	for i := range r.users {
		if r.users[i].ID == userID && r.users[i].DeletedAt == nil {
			now := time.Unix(nowUnix, 0).UTC()
			r.users[i].Status = domain.UserStatusDeleted
			r.users[i].SubscriptionStatus = "cancelled"
			r.users[i].DeletedAt = &now
			r.users[i].DeletedBy = deletedBy
			r.users[i].UpdatedAt = nowUnix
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
			r.users[i].SubscriptionStatus = "free"
			r.users[i].StripeCustomerID = ""
			r.users[i].DeletedAt = nil
			r.users[i].DeletedBy = ""
			return nil
		}
	}
	return domain.ErrUserNotFound
}

func (r *UserRepo) GetCompletionSummary(_ context.Context, firebaseID string) (*domain.CompletionSummary, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failCompletion != nil {
		return nil, r.failCompletion
	}
	for _, u := range r.users {
		if u.FirebaseID == firebaseID && u.DeletedAt == nil {
			flags := map[string]bool{}
			if u.UserMetadata != nil {
				if raw, ok := u.UserMetadata["completionFlags"].(map[string]any); ok {
					for k, v := range raw {
						if b, ok := v.(bool); ok {
							flags[k] = b
						}
					}
				}
			}
			hasProfile := false
			if p, ok := r.profiles[u.ID]; ok && strings.TrimSpace(p.ProfessionalSummary) != "" {
				hasProfile = true
			}
			hasAvatar := u.Avatar != nil && strings.TrimSpace(*u.Avatar) != ""
			return &domain.CompletionSummary{
				HasAvatar:             hasAvatar,
				HasTakenQuestionnaire: u.HasTakenQuestionnaire,
				HasProfileData:        hasProfile,
				HasCVVersions:         r.profileHasCV[u.ID],
				Flags:                 flags,
			}, nil
		}
	}
	return nil, domain.ErrUserNotFound
}

func (r *UserRepo) SetCompletionFlag(_ context.Context, userID int64, flag string, completed bool, nowUnix int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.users {
		if r.users[i].ID == userID && r.users[i].DeletedAt == nil {
			if r.users[i].UserMetadata == nil {
				r.users[i].UserMetadata = map[string]any{}
			}
			cf, ok := r.users[i].UserMetadata["completionFlags"].(map[string]any)
			if !ok {
				cf = map[string]any{}
				r.users[i].UserMetadata["completionFlags"] = cf
			}
			cf[flag] = completed
			r.users[i].UpdatedAt = nowUnix
			return nil
		}
	}
	return domain.ErrUserNotFound
}

func (r *UserRepo) UpsertDevice(_ context.Context, userID int64, patch domain.DeviceSettingsPatch, _ string, nowUnix int64) (*domain.UserDevice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for _, u := range r.users {
		if u.ID == userID && u.DeletedAt == nil {
			found = true
			break
		}
	}
	if !found {
		return nil, domain.ErrUserNotFound
	}
	if r.devices[userID] == nil {
		r.devices[userID] = map[string]*domain.UserDevice{}
	}
	dev, exists := r.devices[userID][patch.DeviceID]
	if !exists {
		dev = &domain.UserDevice{
			ID:       r.nextDeviceID,
			UserID:   userID,
			DeviceID: patch.DeviceID,
			IsActive: true,
		}
		r.nextDeviceID++
		r.devices[userID][patch.DeviceID] = dev
	}
	if patch.DeviceName != nil {
		dev.DeviceName = patch.DeviceName
	}
	if patch.DeviceType != nil {
		dev.DeviceType = patch.DeviceType
	}
	if patch.DeviceModel != nil {
		dev.DeviceModel = patch.DeviceModel
	}
	if patch.DeviceOSVersion != nil {
		dev.DeviceOSVersion = patch.DeviceOSVersion
	}
	if patch.AppVersion != nil {
		dev.AppVersion = patch.AppVersion
	}
	if patch.FCMToken != nil {
		dev.FCMToken = patch.FCMToken
	}
	if patch.Settings != nil {
		dev.Settings = patch.Settings
	}
	if patch.NotificationPreferences != nil {
		dev.NotificationPreferences = patch.NotificationPreferences
	}
	dev.LastActiveAt = nowUnix
	cp := *dev
	return &cp, nil
}

func (r *UserRepo) UpdateBilling(_ context.Context, userID int64, subscriptionStatus, stripeCustomerID, _ string, nowUnix int64) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failUpdate != nil {
		return nil, r.failUpdate
	}
	for i := range r.users {
		if r.users[i].ID == userID && r.users[i].DeletedAt == nil {
			if s := strings.ToLower(strings.TrimSpace(subscriptionStatus)); s != "" {
				r.users[i].SubscriptionStatus = s
			}
			if cid := strings.TrimSpace(stripeCustomerID); cid != "" {
				r.users[i].StripeCustomerID = cid
			}
			r.users[i].UpdatedAt = nowUnix
			cp := r.users[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrUserNotFound
}
