package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepo struct {
	pool *pgxpool.Pool
}

func NewSubscriptionRepo(ctx context.Context, rawURL string) (*SubscriptionRepo, error) {
	connStr := normalizePostgresURL(rawURL)
	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, fmt.Errorf("parse pgx pool config: %w", err)
	}
	// Disable named prepared-statement caching for PgBouncer / Supabase / Neon transaction poolers.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &SubscriptionRepo{pool: pool}, nil
}

func (r *SubscriptionRepo) Close() {
	r.pool.Close()
}

func (r *SubscriptionRepo) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func normalizePostgresURL(raw string) string {
	s := strings.TrimSpace(raw)
	for _, driver := range []string{"+asyncpg", "+psycopg2", "+psycopg"} {
		s = strings.Replace(s, "postgresql"+driver+"://", "postgresql://", 1)
	}
	return s
}

func (r *SubscriptionRepo) GetActiveByUserID(ctx context.Context, userID int64) (*domain.Subscription, error) {
	const query = `
		SELECT id,
		       user_id,
		       COALESCE(rc_product_identifier, ''),
		       COALESCE(provider, 'LOCAL'),
		       expires_at,
		       is_trial_period
		FROM subscriptions
		WHERE user_id = $1
		  AND (expires_at IS NULL OR expires_at > (NOW() AT TIME ZONE 'UTC'))
		ORDER BY purchased_at DESC
		LIMIT 1
	`

	var id, uid int64
	var productID, provider string
	var expiresAt *time.Time
	var isTrial bool

	err := r.pool.QueryRow(ctx, query, userID).Scan(
		&id, &uid, &productID, &provider, &expiresAt, &isTrial,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrSubscriptionNotFound
	}
	if err != nil {
		return nil, err
	}

	status := "ACTIVE"
	if isTrial {
		status = "TRIAL"
	}
	expStr := ""
	if expiresAt != nil {
		expStr = expiresAt.UTC().Format(time.RFC3339)
	}

	return &domain.Subscription{
		ID:        strconv.FormatInt(id, 10),
		UserID:    uid,
		Plan:      productID,
		Provider:  strings.ToUpper(strings.TrimSpace(provider)),
		Status:    status,
		ExpiresAt: expStr,
	}, nil
}
