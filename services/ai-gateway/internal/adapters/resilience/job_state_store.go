package resilience

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

const jobStateKeyPrefix = "ai:job:state:"

// Atomic 2-phase acquire: returns "ACQUIRED" if key was set to "processing",
// otherwise returns the existing state ("processing" or "done").
var acquireJobStateLua = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if cur then
	return cur
end
redis.call("SET", KEYS[1], "processing", "EX", tonumber(ARGV[1]))
return "ACQUIRED"
`)

type RedisJobStateStore struct {
	client *redis.Client
}

func NewRedisJobStateStore(client *redis.Client) *RedisJobStateStore {
	return &RedisJobStateStore{client: client}
}

func (s *RedisJobStateStore) AcquireProcessing(ctx context.Context, jobID string, ttl time.Duration) (bool, string, error) {
	if s == nil || s.client == nil {
		return true, "", nil
	}
	ttlSec := int(ttl.Seconds())
	if ttlSec <= 0 {
		ttlSec = 90
	}
	res, err := acquireJobStateLua.Run(ctx, s.client, []string{jobStateKeyPrefix + jobID}, ttlSec).Text()
	if err != nil {
		return false, "", err
	}
	if res == "ACQUIRED" {
		return true, "", nil
	}
	return false, res, nil
}

func (s *RedisJobStateStore) MarkDone(ctx context.Context, jobID string, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Set(ctx, jobStateKeyPrefix+jobID, "done", ttl).Err()
}

func (s *RedisJobStateStore) Release(ctx context.Context, jobID string) error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Del(ctx, jobStateKeyPrefix+jobID).Err()
}
