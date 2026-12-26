package redisadapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var verifyAndConsumeScript = redis.NewScript(`
local otpKey = KEYS[1]
local attemptsKey = KEYS[2]
local candidate = ARGV[1]
local maxAttempts = tonumber(ARGV[2])

local expected = redis.call("GET", otpKey)
if not expected then
	return 0
end

if expected == candidate then
	redis.call("DEL", otpKey, attemptsKey)
	return 1
end

local attempts = redis.call("INCR", attemptsKey)
local ttl = redis.call("TTL", otpKey)
if ttl > 0 then
	redis.call("EXPIRE", attemptsKey, ttl)
end
if attempts >= maxAttempts then
	redis.call("DEL", otpKey, attemptsKey)
end
return 0
`)

type OTPStore struct {
	client *redis.Client
}

func NewOTPStore(redisURL string) (*OTPStore, error) {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	return &OTPStore{client: redis.NewClient(opts)}, nil
}

func (s *OTPStore) Close() error {
	return s.client.Close()
}

func (s *OTPStore) Ping(ctx context.Context) error {
	return s.client.Ping(ctx).Err()
}

func otpKey(email string) string {
	return "core:otp:login:" + strings.ToLower(strings.TrimSpace(email))
}

func attemptsKey(email string) string {
	return "core:otp:attempts:" + strings.ToLower(strings.TrimSpace(email))
}

func (s *OTPStore) Set(ctx context.Context, email, code string, ttl time.Duration) error {
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, otpKey(email), code, ttl)
	pipe.Del(ctx, attemptsKey(email))
	_, err := pipe.Exec(ctx)
	return err
}

func (s *OTPStore) VerifyAndConsume(ctx context.Context, email, code string, maxAttempts int) (bool, error) {
	res, err := verifyAndConsumeScript.Run(
		ctx,
		s.client,
		[]string{otpKey(email), attemptsKey(email)},
		strings.TrimSpace(code),
		maxAttempts,
	).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}