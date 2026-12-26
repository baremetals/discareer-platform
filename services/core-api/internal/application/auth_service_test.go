package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
)

type fakeOTPStore struct {
	codes map[string]string
}

func newFakeOTPStore() *fakeOTPStore {
	return &fakeOTPStore{codes: make(map[string]string)}
}

func (f *fakeOTPStore) Set(_ context.Context, email, code string, _ time.Duration) error {
	f.codes[email] = code
	return nil
}

func (f *fakeOTPStore) Get(_ context.Context, email string) (string, error) {
	return f.codes[email], nil
}

func (f *fakeOTPStore) Delete(_ context.Context, email string) error {
	delete(f.codes, email)
	return nil
}

type fakeTokenIssuer struct {
	lastUID string
}

func (f *fakeTokenIssuer) IssueTokens(_ context.Context, firebaseUID string) (*ports.AuthTokens, error) {
	f.lastUID = firebaseUID
	return &ports.AuthTokens{
		IDToken:      "signed-jwt-for-" + firebaseUID,
		RefreshToken: "refresh-token",
		ExpiresIn:    "3600",
	}, nil
}

func TestRequestAndVerifyLoginOTP_SuccessAndSingleUse(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserRepo()
	otps := newFakeOTPStore()
	issuer := &fakeTokenIssuer{}
	svc := application.NewAuthService(users, otps, issuer)

	// 1. Request OTP for known user
	if err := svc.RequestLoginOTP(ctx, "Daniel@discareer.co.uk"); err != nil {
		t.Fatalf("unexpected error requesting OTP: %v", err)
	}

	code := otps.codes["daniel@discareer.co.uk"]
	if len(code) != 6 {
		t.Fatalf("expected 6-digit OTP, got %q", code)
	}

	// 2. Verify OTP succeeds and issues tokens for the right Firebase UID
	tokens, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", code)
	if err != nil {
		t.Fatalf("unexpected error verifying OTP: %v", err)
	}
	if issuer.lastUID != "fb_uid_1" || tokens.IDToken != "signed-jwt-for-fb_uid_1" {
		t.Fatalf("unexpected token result: uid=%s token=%+v", issuer.lastUID, tokens)
	}

	// 3. Replaying the same OTP must fail (single-use)
	if _, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", code); !errors.Is(err, application.ErrInvalidOTP) {
		t.Fatalf("expected ErrInvalidOTP on replay, got %v", err)
	}
}

func TestRequestLoginOTP_UnknownEmail(t *testing.T) {
	svc := application.NewAuthService(memory.NewUserRepo(), newFakeOTPStore(), &fakeTokenIssuer{})

	err := svc.RequestLoginOTP(context.Background(), "nobody@example.com")
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
}

func TestVerifyLoginOTP_WrongCode(t *testing.T) {
	ctx := context.Background()
	otps := newFakeOTPStore()
	otps.codes["daniel@discareer.co.uk"] = "123456"
	svc := application.NewAuthService(memory.NewUserRepo(), otps, &fakeTokenIssuer{})

	_, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", "999999")
	if !errors.Is(err, application.ErrInvalidOTP) {
		t.Fatalf("expected ErrInvalidOTP, got %v", err)
	}
}