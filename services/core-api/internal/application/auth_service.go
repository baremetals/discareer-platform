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
)

const MaxOTPAttempts = 5

var ErrInvalidOTP = errors.New("invalid or expired otp")

type AuthService struct {
	users       ports.UserRepository
	otpStore    ports.OTPStore
	tokenIssuer ports.TokenIssuer
	logDevOTP   bool
}

func NewAuthService(
	users ports.UserRepository,
	otpStore ports.OTPStore,
	tokenIssuer ports.TokenIssuer,
	logDevOTP bool,
) *AuthService {
	return &AuthService{
		users:       users,
		otpStore:    otpStore,
		tokenIssuer: tokenIssuer,
		logDevOTP:   logDevOTP,
	}
}

func (s *AuthService) RequestLoginOTP(ctx context.Context, email string) error {
	norm := strings.ToLower(strings.TrimSpace(email))
	if _, err := s.users.GetByEmail(ctx, norm); err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			// Prevent account enumeration: silently succeed for unknown emails.
			return nil
		}
		return err
	}

	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return fmt.Errorf("generate otp: %w", err)
	}
	code := fmt.Sprintf("%06d", n.Int64())

	if err := s.otpStore.Set(ctx, norm, code, 5*time.Minute); err != nil {
		return fmt.Errorf("store otp: %w", err)
	}

	if s.logDevOTP {
		slog.Info("login OTP generated (dev only)", "email", norm, "otp_code", code)
	}
	return nil
}

func (s *AuthService) VerifyLoginOTP(ctx context.Context, email, code string) (*ports.AuthTokens, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	ok, err := s.otpStore.VerifyAndConsume(ctx, norm, strings.TrimSpace(code), MaxOTPAttempts)
	if err != nil {
		return nil, fmt.Errorf("verify otp: %w", err)
	}
	if !ok {
		return nil, ErrInvalidOTP
	}

	user, err := s.users.GetByEmail(ctx, norm)
	if err != nil {
		return nil, err
	}

	return s.tokenIssuer.IssueTokens(ctx, user.FirebaseID)
}