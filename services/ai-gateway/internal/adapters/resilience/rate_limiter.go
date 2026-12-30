package resilience

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"

	"discareer.co.uk/ai-gateway/internal/domain"
)

const globalRateLimitKey = "ai:rl:rpm:global"

// Single-key atomic Lua priority rate limiter (1 Redis command per inference call):
// KEYS[1] = ai:rl:rpm:global
// ARGV[1] = max_allowed_for_priority
// ARGV[2] = window_seconds (60)
var priorityRPMLua = redis.NewScript(`
local current = tonumber(redis.call("GET", KEYS[1]) or "0")
local limit = tonumber(ARGV[1])
if current >= limit then
	return 0
end
local nextVal = redis.call("INCR", KEYS[1])
if nextVal == 1 or redis.call("TTL", KEYS[1]) < 0 then
	redis.call("EXPIRE", KEYS[1], tonumber(ARGV[2]))
end
return 1
`)

// PriorityRateLimiter enforces a shared global RPM budget via a single Redis key
// while reserving Interactive capacity over Background jobs, failing open to a
// local x/time/rate limiter if Redis is transiently unreachable.
type PriorityRateLimiter struct {
	redisClient        redis.Scripter
	globalLimitRPM     int
	backgroundLimitRPM int
	mu                 sync.Mutex
	localInteractive   *rate.Limiter
	localBackground    *rate.Limiter
	fallbackCount      int
}

func NewPriorityRateLimiter(redisClient redis.Scripter, globalRPM int, interactiveReservePct int) *PriorityRateLimiter {
	if globalRPM <= 0 {
		globalRPM = 60
	}
	if interactiveReservePct < 0 || interactiveReservePct > 95 {
		interactiveReservePct = 80
	}
	bgLimit := int(math.Floor(float64(globalRPM) * float64(100-interactiveReservePct) / 100.0))
	if bgLimit < 1 {
		bgLimit = 1
	}

	return &PriorityRateLimiter{
		redisClient:        redisClient,
		globalLimitRPM:     globalRPM,
		backgroundLimitRPM: bgLimit,
		localInteractive:   rate.NewLimiter(rate.Every(time.Minute/time.Duration(globalRPM)), globalRPM),
		localBackground:    rate.NewLimiter(rate.Every(time.Minute/time.Duration(bgLimit)), bgLimit),
	}
}

func (l *PriorityRateLimiter) LimitForPriority(priority domain.Priority) int {
	if priority == domain.PriorityBackground {
		return l.backgroundLimitRPM
	}
	return l.globalLimitRPM
}

func (l *PriorityRateLimiter) Allow(ctx context.Context, priority domain.Priority) (bool, error) {
	limit := l.LimitForPriority(priority)
	if l.redisClient != nil {
		res, err := priorityRPMLua.Run(ctx, l.redisClient, []string{globalRateLimitKey}, limit, 60).Int()
		if err == nil {
			return res == 1, nil
		}
		slog.Warn("ai rate limiter redis unavailable, failing open to local limiter", "err", err)
		l.mu.Lock()
		l.fallbackCount++
		l.mu.Unlock()
	}

	// Local fail-open fallback protects Gemini even if Redis is unreachable.
	if priority == domain.PriorityBackground {
		return l.localBackground.Allow(), nil
	}
	return l.localInteractive.Allow(), nil
}
