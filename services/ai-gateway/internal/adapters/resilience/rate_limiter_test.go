package resilience

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type fakeRedisScripter struct {
	mu      sync.Mutex
	count   int
	failErr error
}

func (f *fakeRedisScripter) Eval(_ context.Context, _ string, _ []string, args ...any) *redis.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return redis.NewCmdResult(nil, f.failErr)
	}
	limit := args[0].(int)
	if f.count >= limit {
		return redis.NewCmdResult(int64(0), nil)
	}
	f.count++
	return redis.NewCmdResult(int64(1), nil)
}

func (f *fakeRedisScripter) EvalSha(ctx context.Context, _ string, keys []string, args ...any) *redis.Cmd {
	return f.Eval(ctx, "", keys, args...)
}
func (f *fakeRedisScripter) EvalRO(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	return f.Eval(ctx, script, keys, args...)
}
func (f *fakeRedisScripter) EvalShaRO(ctx context.Context, sha string, keys []string, args ...any) *redis.Cmd {
	return f.EvalSha(ctx, sha, keys, args...)
}
func (f *fakeRedisScripter) ScriptExists(_ context.Context, hashes ...string) *redis.BoolSliceCmd {
	res := make([]bool, len(hashes))
	for i := range res {
		res[i] = true
	}
	return redis.NewBoolSliceResult(res, nil)
}
func (f *fakeRedisScripter) ScriptLoad(_ context.Context, _ string) *redis.StringCmd {
	return redis.NewStringResult("fake-sha", nil)
}

func TestPriorityRateLimiter_SingleKeyInteractiveProtectedOverBackground(t *testing.T) {
	fakeRedis := &fakeRedisScripter{}
	// 60 global RPM, 80% reserved for interactive -> background cap = 12 RPM.
	limiter := NewPriorityRateLimiter(fakeRedis, 60, 80)

	if got := limiter.LimitForPriority(domain.PriorityBackground); got != 12 {
		t.Fatalf("expected background cap 12, got %d", got)
	}

	for i := 0; i < 12; i++ {
		ok, err := limiter.Allow(context.Background(), domain.PriorityBackground)
		if err != nil || !ok {
			t.Fatalf("expected background call %d allowed, got ok=%v err=%v", i, ok, err)
		}
	}

	// 13th background call MUST be throttled.
	ok, err := limiter.Allow(context.Background(), domain.PriorityBackground)
	if err != nil || ok {
		t.Fatalf("expected background call 13 throttled, got ok=%v err=%v", ok, err)
	}

	// Interactive calls MUST still be allowed up to 60!
	ok, err = limiter.Allow(context.Background(), domain.PriorityInteractive)
	if err != nil || !ok {
		t.Fatalf("expected interactive call allowed while background throttled, got ok=%v err=%v", ok, err)
	}
}

func TestPriorityRateLimiter_RedisDownFailsOpen(t *testing.T) {
	fakeRedis := &fakeRedisScripter{failErr: errors.New("connection refused")}
	limiter := NewPriorityRateLimiter(fakeRedis, 10, 80)

	ok, err := limiter.Allow(context.Background(), domain.PriorityInteractive)
	if err != nil || !ok {
		t.Fatalf("expected fail-open local allowance when redis down, got ok=%v err=%v", ok, err)
	}
}
