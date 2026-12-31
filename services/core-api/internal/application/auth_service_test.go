package application_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/events"
)

type fakeOTPStore struct {
	mu       sync.Mutex
	codes    map[string]string
	attempts map[string]int
	pending  map[string]domain.PendingAuth
}

func newFakeOTPStore() *fakeOTPStore {
	return &fakeOTPStore{
		codes:    make(map[string]string),
		attempts: make(map[string]int),
		pending:  make(map[string]domain.PendingAuth),
	}
}

func (f *fakeOTPStore) key(prefix, email string) string { return prefix + ":" + email }

func (f *fakeOTPStore) SetOTP(_ context.Context, prefix, email, code string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.key(prefix, email)
	f.codes[k] = code
	delete(f.attempts, k)
	return nil
}

func (f *fakeOTPStore) VerifyAndConsumeOTP(_ context.Context, prefix, email, code string, maxAttempts int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.key(prefix, email)
	expected, ok := f.codes[k]
	if !ok {
		return false, nil
	}
	if expected == code {
		delete(f.codes, k)
		delete(f.attempts, k)
		return true, nil
	}
	f.attempts[k]++
	if f.attempts[k] >= maxAttempts {
		delete(f.codes, k)
		delete(f.attempts, k)
	}
	return false, nil
}

func (f *fakeOTPStore) SavePending(_ context.Context, prefix, email string, data domain.PendingAuth, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending[f.key(prefix, email)] = data
	return nil
}

func (f *fakeOTPStore) GetPending(_ context.Context, prefix, email string) (*domain.PendingAuth, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.pending[f.key(prefix, email)]
	if !ok {
		return nil, nil
	}
	return &v, nil
}

func (f *fakeOTPStore) DeletePending(_ context.Context, prefix, email string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pending, f.key(prefix, email))
	return nil
}

type fakeIdentity struct {
	mu            sync.Mutex
	enabledUIDs   []string
	disabledUIDs  []string
	updatedEmails map[string]string
	failEnable    bool
	failDisable   bool
	failEmail     bool
	tokens        map[string]*ports.VerifiedIdentity
}

func newFakeIdentity() *fakeIdentity {
	return &fakeIdentity{
		tokens: map[string]*ports.VerifiedIdentity{
			"valid-google-token": {
				UID: "google_uid_99", Email: "social@discareer.co.uk", EmailVerified: true, Provider: domain.ProviderGoogle,
			},
			"attacker-google-token": {
				UID: "attacker_uid_666", Email: "attacker@evil.com", EmailVerified: true, Provider: domain.ProviderGoogle,
			},
		},
	}
}

func (f *fakeIdentity) GenerateEmailSignInLink(_ context.Context, email, appType, code string) (string, error) {
	return "https://discareer.co.uk/sign-in?email=" + email + "&app=" + appType + "&code=" + code, nil
}
func (f *fakeIdentity) VerifyIDToken(_ context.Context, token string) (*ports.VerifiedIdentity, error) {
	if v, ok := f.tokens[token]; ok {
		return v, nil
	}
	return nil, domain.ErrUnauthorized
}
func (f *fakeIdentity) EnsureUser(_ context.Context, email, _ string) (string, error) {
	return "fb_new_" + email, nil
}
func (f *fakeIdentity) EnableUser(_ context.Context, uid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEnable {
		return errors.New("firebase transiently unavailable")
	}
	f.enabledUIDs = append(f.enabledUIDs, uid)
	return nil
}
func (f *fakeIdentity) DisableUser(_ context.Context, uid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDisable {
		return errors.New("firebase disable unavailable")
	}
	f.disabledUIDs = append(f.disabledUIDs, uid)
	return nil
}
func (f *fakeIdentity) UpdateEmail(_ context.Context, uid, newEmail string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failEmail {
		return errors.New("firebase rejected email")
	}
	if f.updatedEmails == nil {
		f.updatedEmails = map[string]string{}
	}
	f.updatedEmails[uid] = newEmail
	return nil
}
func (f *fakeIdentity) IssueDevIDToken(_ context.Context, uid string) (*ports.AuthTokens, error) {
	return &ports.AuthTokens{IDToken: "dev-jwt-" + uid, RefreshToken: "ref", ExpiresIn: "3600"}, nil
}

type fakePublisher struct {
	mu              sync.Mutex
	otps            []events.LoginOTPRequested
	registered      []events.UserRegistered
	deleted         []events.UserDeleted
	lifecycleEmails []events.LifecycleEmailRequested
}

func (p *fakePublisher) PublishLoginOTPRequested(_ context.Context, evt events.LoginOTPRequested) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.otps = append(p.otps, evt)
	return nil
}

func (p *fakePublisher) PublishUserRegistered(_ context.Context, evt events.UserRegistered) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.registered = append(p.registered, evt)
	return nil
}

func (p *fakePublisher) PublishUserDeleted(_ context.Context, evt events.UserDeleted) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deleted = append(p.deleted, evt)
	return nil
}

func (p *fakePublisher) PublishLifecycleEmailRequested(_ context.Context, evt events.LifecycleEmailRequested) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lifecycleEmails = append(p.lifecycleEmails, evt)
	return nil
}

func TestVerifyLoginOTP_ConcurrentReplayOnlySucceedsOnce(t *testing.T) {
	ctx := context.Background()
	otps := newFakeOTPStore()
	pub := &fakePublisher{}
	svc := application.NewAuthService(memory.NewUserRepo(), otps, newFakeIdentity(), pub, "https://discareer.co.uk", false)

	if err := svc.RequestLoginOTP(ctx, "daniel@discareer.co.uk", "web"); err != nil {
		t.Fatalf("request otp: %v", err)
	}
	code := otps.codes[domain.OTPPrefixLogin+":daniel@discareer.co.uk"]

	const workers = 10
	var successes atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			if res, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", code); err == nil && res.Verified {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()

	if successes.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent redemption to succeed, got %d", successes.Load())
	}
}

func TestRegistrationAndWelcomeEvent(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	otps := newFakeOTPStore()
	pub := &fakePublisher{}
	svc := application.NewAuthService(users, otps, newFakeIdentity(), pub, "https://discareer.co.uk", false)

	err := svc.InitiateRegistration(ctx, application.RegisterInput{
		Email: "new@discareer.co.uk", FirstName: "Jane", LastName: "Doe", AcceptedTerms: true, AppType: "mobile",
	})
	if err != nil {
		t.Fatalf("initiate registration: %v", err)
	}
	if len(pub.otps) != 1 || !strings.Contains(pub.otps[0].MagicLinkURL, "/finish-signup?code=") {
		t.Fatalf("expected app finish-signup link during registration, got %+v", pub.otps)
	}

	code := otps.codes[domain.OTPPrefixRegistration+":new@discareer.co.uk"]
	res, err := svc.VerifyRegistrationOTP(ctx, "new@discareer.co.uk", code)
	if err != nil || !res.Verified || res.URL == "" {
		t.Fatalf("verify registration failed: res=%+v err=%v", res, err)
	}
	if len(pub.registered) != 1 || pub.registered[0].FirstName != "Jane" {
		t.Fatalf("expected 1 user.registered event, got %+v", pub.registered)
	}
}

func TestProviderLogin_BlocksSpoofedEmailAndAccountTakeover(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	users.Seed(domain.User{
		Email: "victim@discareer.co.uk", FirebaseID: "victim_google_uid",
		Status: domain.UserStatusActive, Provider: domain.ProviderGoogle,
	})
	ident := newFakeIdentity()
	// Also simulate a verified token with victim's email but a DIFFERENT UID
	ident.tokens["different-uid-same-email"] = &ports.VerifiedIdentity{
		UID: "different_uid", Email: "victim@discareer.co.uk", EmailVerified: true, Provider: domain.ProviderGoogle,
	}
	svc := application.NewAuthService(users, newFakeOTPStore(), ident, &fakePublisher{}, "https://discareer.co.uk", false)

	// 1. Attacker sends their own valid Google token while spoofing victim's email in JSON body -> Forbidden
	_, err := svc.ProviderLogin(ctx, application.ProviderLoginInput{
		Email: "victim@discareer.co.uk", Provider: domain.ProviderGoogle, RawIDToken: "attacker-google-token",
	})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on spoofed email, got %v", err)
	}

	// 2. Different UID claiming an email whose existing record already has a different FirebaseID -> Forbidden
	_, err = svc.ProviderLogin(ctx, application.ProviderLoginInput{
		RawIDToken: "different-uid-same-email",
	})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when overwriting existing FirebaseID, got %v", err)
	}

	// Victim's FirebaseID must remain intact
	victim, _ := users.GetByEmail(ctx, "victim@discareer.co.uk")
	if victim.FirebaseID != "victim_google_uid" {
		t.Fatalf("victim firebase_id was mutated to %q!", victim.FirebaseID)
	}
}

func TestProviderLogin_CreatesNewSocialUser(t *testing.T) {
	ctx := context.Background()
	pub := &fakePublisher{}
	svc := application.NewAuthService(memory.NewUserRepo(), newFakeOTPStore(), newFakeIdentity(), pub, "https://discareer.co.uk", false)

	user, err := svc.ProviderLogin(ctx, application.ProviderLoginInput{
		Email: "social@discareer.co.uk", FirstName: "Sam", LastName: "Lee",
		FirebaseID: "google_uid_99", Provider: domain.ProviderGoogle, RawIDToken: "valid-google-token",
	})
	if err != nil || user.FirebaseID != "google_uid_99" {
		t.Fatalf("provider login failed: user=%+v err=%v", user, err)
	}
	if len(pub.registered) != 1 {
		t.Fatalf("expected welcome event for new social user")
	}
}

func TestConfirmRestore_FirebaseFailureLeavesPostgresDeleted(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	otps := newFakeOTPStore()
	ident := newFakeIdentity()
	ident.failEnable = true

	deletedAt := time.Now().UTC().Add(-10 * 24 * time.Hour)
	users.Seed(domain.User{
		Email: "deleted@discareer.co.uk", FirebaseID: "fb_del_1", Status: domain.UserStatusDeleted,
		Provider: domain.ProviderEmail, DeletedAt: &deletedAt,
	})
	svc := application.NewAuthService(users, otps, ident, &fakePublisher{}, "https://discareer.co.uk", false)

	_ = svc.RequestRestore(ctx, "deleted@discareer.co.uk")
	code := otps.codes[domain.OTPPrefixRestore+":deleted@discareer.co.uk"]
	if _, err := svc.ConfirmRestore(ctx, "deleted@discareer.co.uk", code); err == nil {
		t.Fatalf("expected error when Firebase EnableUser fails")
	}

	// User must remain deleted in Postgres so they can safely retry restore
	u, _ := users.GetByEmailIncludingDeleted(ctx, "deleted@discareer.co.uk")
	if u.Status != domain.UserStatusDeleted {
		t.Fatalf("expected user to remain deleted after Firebase failure, got status=%q", u.Status)
	}
}

type stubOnboardingPolicy struct {
	policy domain.OnboardingPolicy
}

func (s stubOnboardingPolicy) ResolveOnboardingPolicy(_ context.Context, _ string) domain.OnboardingPolicy {
	return s.policy
}

func TestAuthService_OnboardingPolicyEmitsTrialEventAndNormalizesMetadata(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	otpStore := newFakeOTPStore()
	identity := newFakeIdentity()
	pub := &fakePublisher{}

	svc := application.NewAuthService(users, otpStore, identity, pub, "https://discareer.co.uk", false).
		WithOnboardingPolicy(stubOnboardingPolicy{
			policy: domain.OnboardingPolicy{Status: "TRIAL", TrialDays: 14},
		})

	// 1. Email registration stores policy in PendingAuth and publishes TrialDays on verify
	if err := svc.InitiateRegistration(ctx, application.RegisterInput{
		Email:         "student@discareer.co.uk",
		FirstName:     "Ada",
		LastName:      "Lovelace",
		AcceptedTerms: true,
		AppType:       "web",
		Channel:       "studentCampaign",
		Intent:        "grad_scheme",
	}); err != nil {
		t.Fatalf("InitiateRegistration: %v", err)
	}

	if len(pub.otps) != 1 {
		t.Fatalf("expected 1 OTP published, got %d", len(pub.otps))
	}
	if _, err := svc.VerifyRegistrationOTP(ctx, "student@discareer.co.uk", pub.otps[0].OTPCode); err != nil {
		t.Fatalf("VerifyRegisterOTP: %v", err)
	}

	u, err := users.GetByEmail(ctx, "student@discareer.co.uk")
	if err != nil {
		t.Fatalf("GetByEmail: %v", err)
	}
	if u.UserMetadata["onboarding_channel"] != "student_campaign" || u.UserMetadata["onboarding_intent"] != "grad_scheme" {
		t.Fatalf("unexpected user_metadata: %+v", u.UserMetadata)
	}
	if u.SubscriptionStatus != "free" {
		t.Fatalf("expected initial DB status 'free' (async flip via 006B), got %q", u.SubscriptionStatus)
	}
	if len(pub.registered) != 1 || pub.registered[0].FirebaseID == "" || pub.registered[0].TrialDays != 14 || pub.registered[0].TrialProductID != domain.OnboardingTrialProductID {
		t.Fatalf("expected UserRegistered with TrialDays=14, got %+v", pub.registered)
	}

	// 2. Social signup (/provider) also normalizes channel and publishes TrialDays
	identity.tokens["tok_social_trial"] = &ports.VerifiedIdentity{
		UID:           "fb_social_trial",
		Email:         "social.trial@discareer.co.uk",
		EmailVerified: true,
		Provider:      domain.ProviderGoogle,
	}
	socialUser, err := svc.ProviderLogin(ctx, application.ProviderLoginInput{
		Email:         "social.trial@discareer.co.uk",
		FirstName:     "Grace",
		LastName:      "Hopper",
		AcceptedTerms: true,
		FirebaseID:    "fb_social_trial",
		Provider:      domain.ProviderGoogle,
		RawIDToken:    "tok_social_trial",
		Channel:       "ukVisaPromo",
		Intent:        "skilled_worker",
	})
	if err != nil {
		t.Fatalf("ProviderLogin: %v", err)
	}
	if socialUser.UserMetadata["onboarding_channel"] != "uk_visa_promo" || socialUser.UserMetadata["onboarding_intent"] != "skilled_worker" {
		t.Fatalf("unexpected social user_metadata: %+v", socialUser.UserMetadata)
	}
	if len(pub.registered) != 2 || pub.registered[1].FirebaseID != "fb_social_trial" || pub.registered[1].TrialDays != 14 || pub.registered[1].TrialProductID != domain.OnboardingTrialProductID {
		t.Fatalf("expected 2nd UserRegistered with TrialDays=14, got %+v", pub.registered)
	}

	// 3. FREE policy publishes TrialDays == 0
	svcFree := application.NewAuthService(users, otpStore, identity, pub, "https://discareer.co.uk", false).
		WithOnboardingPolicy(stubOnboardingPolicy{
			policy: domain.OnboardingPolicy{Status: "FREE", TrialDays: 0},
		})
	identity.tokens["tok_social_free"] = &ports.VerifiedIdentity{
		UID:           "fb_social_free",
		Email:         "social.free@discareer.co.uk",
		EmailVerified: true,
		Provider:      domain.ProviderGoogle,
	}
	if _, err := svcFree.ProviderLogin(ctx, application.ProviderLoginInput{
		Email:         "social.free@discareer.co.uk",
		FirstName:     "Alan",
		LastName:      "Turing",
		AcceptedTerms: true,
		FirebaseID:    "fb_social_free",
		Provider:      domain.ProviderGoogle,
		RawIDToken:    "tok_social_free",
	}); err != nil {
		t.Fatalf("ProviderLogin free: %v", err)
	}
	if len(pub.registered) != 3 || pub.registered[2].TrialDays != 0 {
		t.Fatalf("expected 3rd UserRegistered with TrialDays=0, got %+v", pub.registered)
	}
}
