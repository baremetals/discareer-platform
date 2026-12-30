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
