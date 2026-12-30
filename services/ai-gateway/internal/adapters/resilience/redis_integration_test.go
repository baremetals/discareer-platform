//go:build integration

package resilience

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/testkit"
)

func TestRedisResilience_PriorityRateLimiterTTLSelfHealAndJobState(t *testing.T) {
	ctx := context.Background()
	redisURL := testkit.StartRedis(t)

	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("ParseURL failed: %v", err)
	}
	client := redis.NewClient(opt)
	defer func() { _ = client.Close() }()

	t.Run("priority rate limiter caps background and self-heals missing TTL", func(t *testing.T) {
		// Global 10 RPM, 80% reserved for interactive -> background cap = 2 RPM.
		limiter := NewPriorityRateLimiter(client, 10, 80)

		for i := 0; i < 2; i++ {
			ok, err := limiter.Allow(ctx, domain.PriorityBackground)
			if err != nil || !ok {
				t.Fatalf("bg call %d expected allowed, got ok=%v err=%v", i+1, ok, err)
			}
		}
		// 3rd background call must be rejected.
		ok, err := limiter.Allow(ctx, domain.PriorityBackground)
		if err != nil || ok {
			t.Fatalf("bg call 3 expected throttled, got ok=%v err=%v", ok, err)
		}

		// Strip TTL via PERSIST to simulate lost TTL, then verify next interactive Allow self-heals TTL > 0!
		if err := client.Persist(ctx, globalRateLimitKey).Err(); err != nil {
			t.Fatalf("PERSIST failed: %v", err)
		}
		if ttl := client.TTL(ctx, globalRateLimitKey).Val(); ttl != -1 {
			t.Fatalf("expected persisted key TTL -1, got %v", ttl)
		}

		ok, err = limiter.Allow(ctx, domain.PriorityInteractive)
		if err != nil || !ok {
			t.Fatalf("interactive call expected allowed, got ok=%v err=%v", ok, err)
		}
		if ttl := client.TTL(ctx, globalRateLimitKey).Val(); ttl <= 0 {
			t.Fatalf("expected Lua script to self-heal TTL > 0, got %v", ttl)
		}
	})

	t.Run("2-phase RedisJobStateStore atomic acquire, release, and mark done", func(t *testing.T) {
		store := NewRedisJobStateStore(client)

		acquired, state, err := store.AcquireProcessing(ctx, "job-int-1", 90*time.Second)
		if err != nil || !acquired || state != "" {
			t.Fatalf("first acquire unexpected: acquired=%v state=%q err=%v", acquired, state, err)
		}

		// Concurrent acquire sees "processing".
		acquired, state, err = store.AcquireProcessing(ctx, "job-int-1", 90*time.Second)
		if err != nil || acquired || state != "processing" {
			t.Fatalf("second acquire unexpected: acquired=%v state=%q err=%v", acquired, state, err)
		}

		// Release allows transient retry to re-acquire.
		if err := store.Release(ctx, "job-int-1"); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
		acquired, state, err = store.AcquireProcessing(ctx, "job-int-1", 90*time.Second)
		if err != nil || !acquired || state != "" {
			t.Fatalf("re-acquire after release unexpected: acquired=%v state=%q err=%v", acquired, state, err)
		}

		// MarkDone blocks duplicate redelivery with state="done".
		if err := store.MarkDone(ctx, "job-int-1", 24*time.Hour); err != nil {
			t.Fatalf("MarkDone failed: %v", err)
		}
		acquired, state, err = store.AcquireProcessing(ctx, "job-int-1", 90*time.Second)
		if err != nil || acquired || state != "done" {
			t.Fatalf("acquire after done unexpected: acquired=%v state=%q err=%v", acquired, state, err)
		}
	})
}
