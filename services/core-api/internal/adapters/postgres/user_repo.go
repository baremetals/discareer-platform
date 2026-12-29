package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/core-api/internal/domain"
)

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(ctx context.Context, rawURL string) (*UserRepo, error) {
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
	       COALESCE(status, 'active'),
	       COALESCE(role, 'user'),
	       COALESCE(provider, 'system_email_firebase'),
	       COALESCE(provider_id, ''),
	       COALESCE(accepted_terms, false),
	       COALESCE(stripe_customer_id, ''),
	       COALESCE(subscription_status, 'free'),
	       deleted_at,
	       COALESCE(deleted_by, '')
	FROM users
`

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	var rawSubStatus string
	var deletedAt *time.Time
	err := row.Scan(
		&u.ID,
		&u.FirebaseID,
		&u.Email,
		&u.FirstName,
		&u.LastName,
		&u.Status,
		&u.Role,
		&u.Provider,
		&u.ProviderID,
		&u.AcceptedTerms,
		&u.StripeCustomerID,
		&rawSubStatus,
		&deletedAt,
		&u.DeletedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	u.SubscriptionStatus = strings.ToUpper(strings.TrimSpace(rawSubStatus))
	u.DeletedAt = deletedAt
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

func (r *UserRepo) GetByEmailIncludingDeleted(ctx context.Context, email string) (*domain.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	row := r.pool.QueryRow(ctx, selectUserCols+`WHERE LOWER(email) = $1 LIMIT 1`, norm)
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

func (r *UserRepo) Create(ctx context.Context, user *domain.User) (*domain.User, error) {
	const query = `
		INSERT INTO users (
			email, first_name, last_name, firebase_id, status, role,
			provider, provider_id, accepted_terms, has_taken_questionnaire,
			has_user_onboarded, verified_at, subscription_status, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, NULLIF($8, ''), $9, false,
			false, NOW() AT TIME ZONE 'UTC', 'free',
			NOW() AT TIME ZONE 'UTC', NOW() AT TIME ZONE 'UTC'
		)
		RETURNING id
	`
	status := user.Status
	if status == "" {
		status = domain.UserStatusActive
	}
	role := user.Role
	if role == "" {
		role = "user"
	}
	provider := user.Provider
	if provider == "" {
		provider = domain.ProviderEmail
	}

	var id int64
	err := r.pool.QueryRow(ctx, query,
		strings.ToLower(strings.TrimSpace(user.Email)),
		user.FirstName,
		user.LastName,
		user.FirebaseID,
		status,
		role,
		provider,
		user.ProviderID,
		user.AcceptedTerms,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, domain.ErrUserAlreadyExists
		}
		return nil, err
	}

	created := *user
	created.ID = id
	created.Status = status
	created.Role = role
	created.Provider = provider
	created.SubscriptionStatus = "FREE"
	return &created, nil
}

func (r *UserRepo) UpdateFirebaseID(ctx context.Context, userID int64, firebaseID string) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE users SET firebase_id = $1, updated_at = NOW() AT TIME ZONE 'UTC' WHERE id = $2`,
		firebaseID, userID,
	)
	return err
}

func (r *UserRepo) RestoreActive(ctx context.Context, userID int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET status = 'active',
		    deleted_at = NULL,
		    deleted_by = NULL,
		    updated_at = NOW() AT TIME ZONE 'UTC'
		WHERE id = $1
	`, userID)
	return err
}

func (r *UserRepo) ResetAndRestore(ctx context.Context, userID int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET status = 'active',
		    subscription_status = 'free',
		    stripe_customer_id = NULL,
		    selected_career_paths = '[]'::jsonb,
		    selected_interests = '[]'::jsonb,
		    deleted_at = NULL,
		    deleted_by = NULL,
		    updated_at = NOW() AT TIME ZONE 'UTC'
		WHERE id = $1
	`, userID)
	return err
}
