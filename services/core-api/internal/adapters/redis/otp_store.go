package redisadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"discareer.co.uk/core-api/internal/domain"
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

func normEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func otpKey(prefix, email string) string {
	return fmt.Sprintf("core:otp:%s:%s", prefix, normEmail(email))
}

func attemptsKey(prefix, email string) string {
	return fmt.Sprintf("core:otp_attempts:%s:%s", prefix, normEmail(email))
}

func pendingKey(prefix, email string) string {
	return fmt.Sprintf("core:pending:%s:%s", prefix, normEmail(email))
}

func (s *OTPStore) SetOTP(ctx context.Context, prefix, email, code string, ttl time.Duration) error {
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, otpKey(prefix, email), code, ttl)
	pipe.Del(ctx, attemptsKey(prefix, email))
	_, err := pipe.Exec(ctx)
	return err
}

func (s *OTPStore) VerifyAndConsumeOTP(ctx context.Context, prefix, email, code string, maxAttempts int) (bool, error) {
	res, err := verifyAndConsumeScript.Run(
		ctx,
		s.client,
		[]string{otpKey(prefix, email), attemptsKey(prefix, email)},
		strings.TrimSpace(code),
		maxAttempts,
	).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func (s *OTPStore) SavePending(ctx context.Context, prefix, email string, data domain.PendingAuth, ttl time.Duration) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal pending auth: %w", err)
	}
	return s.client.Set(ctx, pendingKey(prefix, email), raw, ttl).Err()
}

func (s *OTPStore) GetPending(ctx context.Context, prefix, email string) (*domain.PendingAuth, error) {
	raw, err := s.client.Get(ctx, pendingKey(prefix, email)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var data domain.PendingAuth
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("unmarshal pending auth: %w", err)
	}
	return &data, nil
}

func (s *OTPStore) DeletePending(ctx context.Context, prefix, email string) error {
	return s.client.Del(ctx, pendingKey(prefix, email)).Err()
}
