//go:build integration

package redisadapter

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/testkit"
)

func TestOTPStore_RealRedisLuaReplayAndLockout(t *testing.T) {
	ctx := context.Background()
	redisURL := testkit.StartRedis(t)

	store, err := NewOTPStore(redisURL)
	if err != nil {
		t.Fatalf("NewOTPStore failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	t.Run("10-goroutine concurrent replay succeeds strictly once", func(t *testing.T) {
		if err := store.SetOTP(ctx, "login", "Replay@Discareer.co.uk", "123456", time.Minute); err != nil {
			t.Fatalf("SetOTP failed: %v", err)
		}
		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, vErr := store.VerifyAndConsumeOTP(ctx, "login", "replay@discareer.co.uk", "123456", 5)
				if vErr != nil {
					t.Errorf("VerifyAndConsumeOTP error: %v", vErr)
					return
				}
				if ok {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		if got := wins.Load(); got != 1 {
			t.Fatalf("expected strictly 1 concurrent OTP redemption win, got %d", got)
		}
	})

	t.Run("5 failed attempts delete OTP and lock out valid code", func(t *testing.T) {
		if err := store.SetOTP(ctx, "login", "lockout@discareer.co.uk", "654321", time.Minute); err != nil {
			t.Fatalf("SetOTP failed: %v", err)
		}
		for i := 0; i < 5; i++ {
			ok, err := store.VerifyAndConsumeOTP(ctx, "login", "lockout@discareer.co.uk", "000000", 5)
			if err != nil || ok {
				t.Fatalf("attempt %d: expected false/nil, got ok=%v err=%v", i+1, ok, err)
			}
		}
		// 6th attempt with the REAL code must fail because Lua script deleted the OTP!
		ok, err := store.VerifyAndConsumeOTP(ctx, "login", "lockout@discareer.co.uk", "654321", 5)
		if err != nil || ok {
			t.Fatalf("expected OTP deleted after 5 failures, got ok=%v err=%v", ok, err)
		}
	})

	t.Run("pending auth round-trip and delete", func(t *testing.T) {
		want := domain.PendingAuth{
			Email:         "pending@discareer.co.uk",
			FirstName:     "Grace",
			LastName:      "Hopper",
			AcceptedTerms: true,
		}
		if err := store.SavePending(ctx, "register", want.Email, want, time.Minute); err != nil {
			t.Fatalf("SavePending failed: %v", err)
		}
		got, err := store.GetPending(ctx, "register", want.Email)
		if err != nil || got == nil || got.FirstName != "Grace" || !got.AcceptedTerms {
			t.Fatalf("GetPending mismatch: got=%+v err=%v", got, err)
		}
		if err := store.DeletePending(ctx, "register", want.Email); err != nil {
			t.Fatalf("DeletePending failed: %v", err)
		}
		after, err := store.GetPending(ctx, "register", want.Email)
		if err != nil || after != nil {
			t.Fatalf("expected nil after DeletePending, got %+v err=%v", after, err)
		}
	})
}
