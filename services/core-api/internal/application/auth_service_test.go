package application_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/ports"
)

type fakeOTPStore struct {
	mu       sync.Mutex
	codes    map[string]string
	attempts map[string]int
}

func newFakeOTPStore() *fakeOTPStore {
	return &fakeOTPStore{
		codes:    make(map[string]string),
		attempts: make(map[string]int),
	}
}

func (f *fakeOTPStore) Set(_ context.Context, email, code string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[email] = code
	delete(f.attempts, email)
	return nil
}

func (f *fakeOTPStore) VerifyAndConsume(_ context.Context, email, code string, maxAttempts int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	expected, ok := f.codes[email]
	if !ok {
		return false, nil
	}
	if expected == code {
		delete(f.codes, email)
		delete(f.attempts, email)
		return true, nil
	}
	f.attempts[email]++
	if f.attempts[email] >= maxAttempts {
		delete(f.codes, email)
		delete(f.attempts, email)
	}
	return false, nil
}

type fakeTokenIssuer struct{}

func (f *fakeTokenIssuer) IssueTokens(_ context.Context, firebaseUID string) (*ports.AuthTokens, error) {
	return &ports.AuthTokens{IDToken: "jwt-" + firebaseUID, RefreshToken: "ref", ExpiresIn: "3600"}, nil
}

type fakePublisher struct {
	mu        sync.Mutex
	published []string
}

func (p *fakePublisher) PublishLoginOTPRequested(_ context.Context, email, _ string, _ time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.published = append(p.published, email)
	return nil
}

func TestVerifyLoginOTP_ConcurrentReplayOnlySucceedsOnce(t *testing.T) {
	ctx := context.Background()
	otps := newFakeOTPStore()
	pub := &fakePublisher{}
	svc := application.NewAuthService(memory.NewUserRepo(), otps, &fakeTokenIssuer{}, pub, false)

	if err := svc.RequestLoginOTP(ctx, "daniel@discareer.co.uk"); err != nil {
		t.Fatalf("request otp: %v", err)
	}
	if len(pub.published) != 1 || pub.published[0] != "daniel@discareer.co.uk" {
		t.Fatalf("expected 1 published OTP event, got %v", pub.published)
	}
	code := otps.codes["daniel@discareer.co.uk"]

	const workers = 10
	var successes atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			if _, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", code); err == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()

	if successes.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent redemption to succeed, got %d", successes.Load())
	}
}

func TestVerifyLoginOTP_LockoutAfterMaxAttempts(t *testing.T) {
	ctx := context.Background()
	otps := newFakeOTPStore()
	svc := application.NewAuthService(memory.NewUserRepo(), otps, &fakeTokenIssuer{}, &fakePublisher{}, false)

	_ = svc.RequestLoginOTP(ctx, "daniel@discareer.co.uk")
	realCode := otps.codes["daniel@discareer.co.uk"]

	for range application.MaxOTPAttempts {
		if _, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", "000000"); !errors.Is(err, application.ErrInvalidOTP) {
			t.Fatalf("expected ErrInvalidOTP on wrong attempt")
		}
	}

	if _, err := svc.VerifyLoginOTP(ctx, "daniel@discareer.co.uk", realCode); !errors.Is(err, application.ErrInvalidOTP) {
		t.Fatalf("expected OTP to be invalidated after lockout, got %v", err)
	}
}

func TestRequestLoginOTP_UnknownEmailDoesNotEnumerateOrPublish(t *testing.T) {
	otps := newFakeOTPStore()
	pub := &fakePublisher{}
	svc := application.NewAuthService(memory.NewUserRepo(), otps, &fakeTokenIssuer{}, pub, false)

	if err := svc.RequestLoginOTP(context.Background(), "nobody@example.com"); err != nil {
		t.Fatalf("expected nil to avoid email enumeration, got %v", err)
	}
	if len(otps.codes) != 0 || len(pub.published) != 0 {
		t.Fatalf("expected no OTP stored or published for unknown email")
	}
}