package application

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/events"
)

const (
	MaxOTPAttempts = 5
	otpTTL         = 5 * time.Minute
)

var ErrInvalidOTP = domain.ErrInvalidOTP

type RegisterInput struct {
	Email         string
	FirstName     string
	LastName      string
	AcceptedTerms bool
	AppType       string
	Channel       string
	Intent        string
}

type ProviderLoginInput struct {
	Email         string
	FirstName     string
	LastName      string
	AcceptedTerms bool
	FirebaseID    string
	Provider      string
	ProviderID    string
	RawIDToken    string
	Channel       string
	Intent        string
}

type VerifyOTPResult struct {
	Verified bool
	URL      string
	Email    string
}

type AuthService struct {
	users      ports.UserRepository
	otpStore   ports.OTPStore
	identity   ports.IdentityProvider
	publisher  ports.EventPublisher
	onboarding ports.OnboardingPolicyProvider
	domainURL  string
	logDevOTP  bool
	nowFn      func() time.Time
}

func NewAuthService(
	users ports.UserRepository,
	otpStore ports.OTPStore,
	identity ports.IdentityProvider,
	publisher ports.EventPublisher,
	domainURL string,
	logDevOTP bool,
) *AuthService {
	if strings.TrimSpace(domainURL) == "" {
		domainURL = "https://discareer.co.uk"
	}
	return &AuthService{
		users:     users,
		otpStore:  otpStore,
		identity:  identity,
		publisher: publisher,
		domainURL: strings.TrimRight(domainURL, "/"),
		logDevOTP: logDevOTP,
		nowFn:     func() time.Time { return time.Now().UTC() },
	}
}

func (s *AuthService) WithOnboardingPolicy(provider ports.OnboardingPolicyProvider) *AuthService {
	s.onboarding = provider
	return s
}

func (s *AuthService) resolveOnboardingPolicy(ctx context.Context, channel string) domain.OnboardingPolicy {
	if s.onboarding == nil {
		return domain.OnboardingPolicy{Status: "FREE", TrialDays: 0}
	}
	return s.onboarding.ResolveOnboardingPolicy(ctx, channel)
}

func generateOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generate otp: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// 1. POST /api/identity/auth — initiate new email registration
func (s *AuthService) InitiateRegistration(ctx context.Context, in RegisterInput) error {
	norm := strings.ToLower(strings.TrimSpace(in.Email))
	if existing, err := s.users.GetByEmailIncludingDeleted(ctx, norm); err == nil && existing != nil {
		return domain.ErrUserAlreadyExists
	} else if err != nil && !errors.Is(err, domain.ErrUserNotFound) {
		return err
	}

	code, err := generateOTP()
	if err != nil {
		return err
	}

	policy := s.resolveOnboardingPolicy(ctx, in.Channel)

	pending := domain.PendingAuth{
		Email:                     norm,
		FirstName:                 strings.TrimSpace(in.FirstName),
		LastName:                  strings.TrimSpace(in.LastName),
		AcceptedTerms:             in.AcceptedTerms,
		AppType:                   in.AppType,
		Channel:                   domain.CamelToSnake(in.Channel),
		Intent:                    strings.TrimSpace(in.Intent),
		InitialSubscriptionStatus: strings.ToUpper(strings.TrimSpace(policy.Status)),
		TrialDurationDays:         policy.TrialDays,
		LastResendAt:              s.nowFn(),
	}
	if err := s.otpStore.SavePending(ctx, domain.OTPPrefixRegistration, norm, pending, otpTTL); err != nil {
		return fmt.Errorf("save pending registration: %w", err)
	}
	if err := s.otpStore.SetOTP(ctx, domain.OTPPrefixRegistration, norm, code, otpTTL); err != nil {
		return fmt.Errorf("store registration otp: %w", err)
	}

	// Send app verification URL (not a live Firebase link) until verify-register-otp creates the DB user.
	verifyURL := fmt.Sprintf("%s/finish-signup?code=%s", s.domainURL, code)
	return s.publishOTPEmail(ctx, norm, pending.FirstName, code, verifyURL, "Verify your discareer account")
}

// 2. POST /api/identity/auth/verify-register-otp — finalize registration
func (s *AuthService) VerifyRegistrationOTP(ctx context.Context, email, code string) (*VerifyOTPResult, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	ok, err := s.otpStore.VerifyAndConsumeOTP(ctx, domain.OTPPrefixRegistration, norm, code, MaxOTPAttempts)
	if err != nil {
		return nil, fmt.Errorf("verify registration otp: %w", err)
	}
	if !ok {
		return nil, domain.ErrInvalidOTP
	}

	pending, err := s.otpStore.GetPending(ctx, domain.OTPPrefixRegistration, norm)
	if err != nil || pending == nil {
		return nil, domain.ErrInvalidOTP
	}
	_ = s.otpStore.DeletePending(ctx, domain.OTPPrefixRegistration, norm)

	displayName := strings.TrimSpace(pending.FirstName + " " + pending.LastName)
	uid, err := s.identity.EnsureUser(ctx, norm, displayName)
	if err != nil {
		return nil, err
	}

	created, err := s.users.Create(ctx, &domain.User{
		Email:         norm,
		FirstName:     pending.FirstName,
		LastName:      pending.LastName,
		FirebaseID:    uid,
		Status:        domain.UserStatusActive,
		Role:          "user",
		Provider:      domain.ProviderEmail,
		AcceptedTerms: pending.AcceptedTerms,
		UserMetadata:  domain.BuildOnboardingMetadata(pending.Channel, pending.Intent),
	})
	if err != nil {
		return nil, err
	}

	if s.publisher != nil {
		regEvt := events.UserRegistered{
			UserID:     created.ID,
			FirebaseID: created.FirebaseID,
			Email:      created.Email,
			FirstName:  created.FirstName,
		}
		if strings.EqualFold(pending.InitialSubscriptionStatus, "TRIAL") && pending.TrialDurationDays > 0 {
			regEvt.TrialDays = pending.TrialDurationDays
			regEvt.TrialProductID = domain.OnboardingTrialProductID
		}
		if pubErr := s.publisher.PublishUserRegistered(ctx, regEvt); pubErr != nil {
			slog.Error("failed to publish user.registered welcome event", "user_id", created.ID, "err", pubErr)
		}
	}

	link, err := s.identity.GenerateEmailSignInLink(ctx, norm, pending.AppType, code)
	if err != nil {
		return nil, err
	}

	return &VerifyOTPResult{Verified: true, URL: link, Email: norm}, nil
}

// 3. POST /api/identity/auth/login — initiate passwordless email login
func (s *AuthService) RequestLoginOTP(ctx context.Context, email, appType string) error {
	norm := strings.ToLower(strings.TrimSpace(email))
	user, err := s.users.GetByEmail(ctx, norm)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return nil // Prevent account enumeration
		}
		return err
	}

	if err := domain.CheckCanAuthenticate(user, domain.ProviderEmail); err != nil {
		return err
	}

	code, err := generateOTP()
	if err != nil {
		return err
	}

	pending := domain.PendingAuth{
		Email:        norm,
		FirstName:    user.FirstName,
		AppType:      appType,
		LastResendAt: s.nowFn(),
	}
	if err := s.otpStore.SavePending(ctx, domain.OTPPrefixLogin, norm, pending, otpTTL); err != nil {
		return fmt.Errorf("save pending login: %w", err)
	}
	if err := s.otpStore.SetOTP(ctx, domain.OTPPrefixLogin, norm, code, otpTTL); err != nil {
		return fmt.Errorf("store login otp: %w", err)
	}

	return s.dispatchLoginOTPEmail(ctx, norm, user.FirstName, appType, code)
}

// 4. POST /api/identity/auth/verify-login-otp
func (s *AuthService) VerifyLoginOTP(ctx context.Context, email, code string) (*VerifyOTPResult, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	ok, err := s.otpStore.VerifyAndConsumeOTP(ctx, domain.OTPPrefixLogin, norm, code, MaxOTPAttempts)
	if err != nil {
		return nil, fmt.Errorf("verify login otp: %w", err)
	}
	if !ok {
		return nil, domain.ErrInvalidOTP
	}

	appType := "mobile"
	if pending, _ := s.otpStore.GetPending(ctx, domain.OTPPrefixLogin, norm); pending != nil && pending.AppType != "" {
		appType = pending.AppType
	}
	_ = s.otpStore.DeletePending(ctx, domain.OTPPrefixLogin, norm)

	if _, err := s.users.GetByEmail(ctx, norm); err != nil {
		return nil, err
	}

	link, err := s.identity.GenerateEmailSignInLink(ctx, norm, appType, code)
	if err != nil {
		return nil, err
	}

	return &VerifyOTPResult{Verified: true, URL: link, Email: norm}, nil
}

// 5. POST /api/identity/auth/resend-otp-code — dispatches the exact link & subject per prefix
func (s *AuthService) ResendOTP(ctx context.Context, email, prefix string) error {
	norm := strings.ToLower(strings.TrimSpace(email))
	switch prefix {
	case domain.OTPPrefixRegistration, domain.OTPPrefixLogin, domain.OTPPrefixRestore:
	default:
		prefix = domain.OTPPrefixLogin
	}

	pending, err := s.otpStore.GetPending(ctx, prefix, norm)
	if err != nil {
		return err
	}
	if pending == nil {
		return domain.ErrInvalidOTP
	}

	if err := domain.CheckResendEligibility(pending, s.nowFn()); err != nil {
		return err
	}

	code, err := generateOTP()
	if err != nil {
		return err
	}

	pending.ResendCount++
	pending.LastResendAt = s.nowFn()
	if err := s.otpStore.SavePending(ctx, prefix, norm, *pending, otpTTL); err != nil {
		return err
	}
	if err := s.otpStore.SetOTP(ctx, prefix, norm, code, otpTTL); err != nil {
		return err
	}

	switch prefix {
	case domain.OTPPrefixRestore:
		restoreURL := fmt.Sprintf("%s/restore-account?code=%s", s.domainURL, code)
		return s.publishOTPEmail(ctx, norm, pending.FirstName, code, restoreURL, "Restore your discareer account")
	case domain.OTPPrefixRegistration:
		verifyURL := fmt.Sprintf("%s/finish-signup?code=%s", s.domainURL, code)
		return s.publishOTPEmail(ctx, norm, pending.FirstName, code, verifyURL, "Verify your discareer account")
	default:
		return s.dispatchLoginOTPEmail(ctx, norm, pending.FirstName, pending.AppType, code)
	}
}

// 6. POST /api/identity/auth/provider — Google / Apple social login (strictly trusts verified JWT claims)
func (s *AuthService) ProviderLogin(ctx context.Context, in ProviderLoginInput) (*domain.User, error) {
	if strings.TrimSpace(in.RawIDToken) == "" {
		return nil, domain.ErrUnauthorized
	}

	verified, err := s.identity.VerifyIDToken(ctx, in.RawIDToken)
	if err != nil || verified == nil || verified.UID == "" {
		return nil, domain.ErrUnauthorized
	}
	// Reject any mismatch between claimed body values and cryptographically verified JWT claims
	if in.FirebaseID != "" && verified.UID != in.FirebaseID {
		return nil, domain.ErrForbidden
	}
	if in.Email != "" && verified.Email != "" && !strings.EqualFold(strings.TrimSpace(in.Email), verified.Email) {
		return nil, domain.ErrForbidden
	}
	if in.Provider != "" && verified.Provider != "" && in.Provider != verified.Provider {
		return nil, domain.ErrForbidden
	}

	verifiedEmail := verified.Email
	verifiedProvider := verified.Provider
	if verifiedEmail == "" || verifiedProvider == "" {
		return nil, domain.ErrUnauthorized
	}

	user, err := s.users.GetByFirebaseID(ctx, verified.UID)
	if errors.Is(err, domain.ErrUserNotFound) && verified.EmailVerified {
		user, err = s.users.GetByEmail(ctx, verifiedEmail)
	}
	if err != nil && !errors.Is(err, domain.ErrUserNotFound) {
		return nil, err
	}

	if user != nil {
		if err := domain.CheckCanAuthenticate(user, verifiedProvider); err != nil {
			return nil, err
		}
		// Never overwrite an existing different non-empty FirebaseID (prevents account takeover)
		if user.FirebaseID != "" && user.FirebaseID != verified.UID {
			return nil, domain.ErrForbidden
		}
		if user.FirebaseID == "" {
			if err := s.users.UpdateFirebaseID(ctx, user.ID, verified.UID); err != nil {
				return nil, err
			}
			user.FirebaseID = verified.UID
		}
		return user, nil
	}

	policy := s.resolveOnboardingPolicy(ctx, in.Channel)

	created, err := s.users.Create(ctx, &domain.User{
		Email:         verifiedEmail,
		FirstName:     strings.TrimSpace(in.FirstName),
		LastName:      strings.TrimSpace(in.LastName),
		FirebaseID:    verified.UID,
		Status:        domain.UserStatusActive,
		Role:          "user",
		Provider:      verifiedProvider,
		ProviderID:    in.ProviderID,
		AcceptedTerms: in.AcceptedTerms,
		UserMetadata:  domain.BuildOnboardingMetadata(in.Channel, in.Intent),
	})
	if err != nil {
		return nil, err
	}

	if s.publisher != nil {
		regEvt := events.UserRegistered{
			UserID:     created.ID,
			FirebaseID: created.FirebaseID,
			Email:      created.Email,
			FirstName:  created.FirstName,
		}
		if strings.EqualFold(policy.Status, "TRIAL") && policy.TrialDays > 0 {
			regEvt.TrialDays = policy.TrialDays
			regEvt.TrialProductID = domain.OnboardingTrialProductID
		}
		if pubErr := s.publisher.PublishUserRegistered(ctx, regEvt); pubErr != nil {
			slog.Error("failed to publish user.registered welcome event", "user_id", created.ID, "err", pubErr)
		}
	}
	return created, nil
}

// 7. POST /api/identity/auth/request-restore
func (s *AuthService) RequestRestore(ctx context.Context, email string) error {
	norm := strings.ToLower(strings.TrimSpace(email))
	user, err := s.users.GetByEmailIncludingDeleted(ctx, norm)
	if err != nil {
		return err
	}
	if !strings.EqualFold(user.Status, domain.UserStatusDeleted) {
		return domain.ErrAccountNotDeleted
	}

	code, err := generateOTP()
	if err != nil {
		return err
	}

	pending := domain.PendingAuth{
		Email:        norm,
		FirstName:    user.FirstName,
		LastResendAt: s.nowFn(),
	}
	if err := s.otpStore.SavePending(ctx, domain.OTPPrefixRestore, norm, pending, otpTTL); err != nil {
		return err
	}
	if err := s.otpStore.SetOTP(ctx, domain.OTPPrefixRestore, norm, code, otpTTL); err != nil {
		return err
	}

	restoreURL := fmt.Sprintf("%s/restore-account?code=%s", s.domainURL, code)
	return s.publishOTPEmail(ctx, norm, user.FirstName, code, restoreURL, "Restore your discareer account")
}

// 8. POST /api/identity/auth/confirm-restore — re-enables Firebase FIRST (idempotent), then flips Postgres
func (s *AuthService) ConfirmRestore(ctx context.Context, email, code string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	ok, err := s.otpStore.VerifyAndConsumeOTP(ctx, domain.OTPPrefixRestore, norm, code, MaxOTPAttempts)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", domain.ErrInvalidOTP
	}
	_ = s.otpStore.DeletePending(ctx, domain.OTPPrefixRestore, norm)

	user, err := s.users.GetByEmailIncludingDeleted(ctx, norm)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(user.Status, domain.UserStatusDeleted) {
		return "", domain.ErrAccountNotDeleted
	}

	// Re-enable Firebase first so a transient Firebase error never leaves Postgres active while Firebase stays disabled.
	if err := s.identity.EnableUser(ctx, user.FirebaseID); err != nil {
		return "", err
	}

	isPre90 := user.DeletedAt != nil && s.nowFn().Sub(*user.DeletedAt) <= domain.RestoreGraceWindow
	if isPre90 {
		if err := s.users.RestoreActive(ctx, user.ID); err != nil {
			return "", err
		}
		return "Your account has been successfully restored. Please try logging in again.", nil
	}

	if err := s.users.ResetAndRestore(ctx, user.ID); err != nil {
		return "", err
	}
	return "Your account has been successfully recreated. Please try logging in again.", nil
}

func (s *AuthService) IssueDevTokenForEmail(ctx context.Context, email string) (*ports.AuthTokens, error) {
	user, err := s.users.GetByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return nil, err
	}
	return s.identity.IssueDevIDToken(ctx, user.FirebaseID)
}

func (s *AuthService) dispatchLoginOTPEmail(ctx context.Context, email, firstName, appType, code string) error {
	magicURL, err := s.identity.GenerateEmailSignInLink(ctx, email, appType, code)
	if err != nil {
		slog.Warn("falling back to domain link for OTP email", "err", err)
		magicURL = fmt.Sprintf("%s/verify-magic-link?code=%s", s.domainURL, code)
	}
	return s.publishOTPEmail(ctx, email, firstName, code, magicURL, "Sign in to discareer")
}

func (s *AuthService) publishOTPEmail(ctx context.Context, email, firstName, code, url, subject string) error {
	if s.publisher != nil {
		if err := s.publisher.PublishLoginOTPRequested(ctx, events.LoginOTPRequested{
			Email:            email,
			FirstName:        firstName,
			OTPCode:          code,
			MagicLinkURL:     url,
			Subject:          subject,
			ExpiresInSeconds: int(otpTTL.Seconds()),
		}); err != nil {
			return fmt.Errorf("publish otp event: %w", err)
		}
	}
	if s.logDevOTP {
		slog.Info("OTP generated (dev only)", "email", email, "subject", subject, "otp_code", code)
	}
	return nil
}
