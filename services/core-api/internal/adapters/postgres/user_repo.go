package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(ctx context.Context, rawURL string) (*UserRepo, error) {
	connStr := normalizePostgresURL(rawURL)
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &UserRepo{pool: pool}, nil
}

func (r *UserRepo) Close() {
	r.pool.Close()
}

func (r *UserRepo) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func normalizePostgresURL(raw string) string {
	s := strings.TrimSpace(raw)
	for _, driver := range []string{"+asyncpg", "+psycopg2", "+psycopg"} {
		s = strings.Replace(s, "postgresql"+driver+"://", "postgresql://", 1)
	}
	return s
}

const selectUserCols = `
	SELECT id,
	       COALESCE(firebase_id, ''),
	       email,
	       COALESCE(first_name, ''),
	       COALESCE(last_name, ''),
	       COALESCE(stripe_customer_id, ''),
	       COALESCE(subscription_status, 'free')
	FROM users
`

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	var rawStatus string
	err := row.Scan(
		&u.ID,
		&u.FirebaseID,
		&u.Email,
		&u.FirstName,
		&u.LastName,
		&u.StripeCustomerID,
		&rawStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	u.SubscriptionStatus = strings.ToUpper(strings.TrimSpace(rawStatus))
	return &u, nil
}

func (r *UserRepo) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE id = $1 AND deleted_at IS NULL LIMIT 1`, id)
	return scanUser(row)
}

func (r *UserRepo) GetByEmail(ctx context.Context, email string) (*domain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE LOWER(email) = $1 AND deleted_at IS NULL LIMIT 1`, norm)
	return scanUser(row)
}

func (r *UserRepo) GetByFirebaseID(ctx context.Context, firebaseID string) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE firebase_id = $1 AND deleted_at IS NULL LIMIT 1`, firebaseID)
	return scanUser(row)
}

func (r *UserRepo) GetByStripeCustomerID(ctx context.Context, stripeID string) (*domain.User, error) {
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE stripe_customer_id = $1 AND deleted_at IS NULL LIMIT 1`, stripeID)
	return scanUser(row)
}