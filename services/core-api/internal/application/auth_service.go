package application

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"discareer.co.uk/core-api/internal/ports"
)

var ErrInvalidOTP = errors.New("invalid or expired otp")

type AuthService struct {
	users       ports.UserRepository
	otpStore    ports.OTPStore
	tokenIssuer ports.TokenIssuer
}

func NewAuthService(users ports.UserRepository, otpStore ports.OTPStore, tokenIssuer ports.TokenIssuer) *AuthService {
	return &AuthService{
		users:       users,
		otpStore:    otpStore,
		tokenIssuer: tokenIssuer,
	}
}

func (s *AuthService) RequestLoginOTP(ctx context.Context, email string) error {
	norm := strings.ToLower(strings.TrimSpace(email))
	if _, err := s.users.GetByEmail(ctx, norm); err != nil {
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

	// Local dev delivery (Phase 2 worker-service will send the real email via async queue)
	slog.Info("login OTP generated", "email", norm, "otp_code", code)
	return nil
}

func (s *AuthService) VerifyLoginOTP(ctx context.Context, email, code string) (*ports.AuthTokens, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	expected, err := s.otpStore.Get(ctx, norm)
	if err != nil {
		return nil, fmt.Errorf("load otp: %w", err)
	}
	if expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(strings.TrimSpace(code))) != 1 {
		return nil, ErrInvalidOTP
	}

	user, err := s.users.GetByEmail(ctx, norm)
	if err != nil {
		return nil, err
	}

	_ = s.otpStore.Delete(ctx, norm) // Single-use OTP
	return s.tokenIssuer.IssueTokens(ctx, user.FirebaseID)
}