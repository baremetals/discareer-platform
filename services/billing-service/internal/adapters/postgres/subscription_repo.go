package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepo struct {
	pool *pgxpool.Pool
}

func NewSubscriptionRepo(ctx context.Context, databaseURL string) (*SubscriptionRepo, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// PgBouncer transaction-pooling compatibility (INC-010): never cache server-side prepared statements.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 15 * time.Minute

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

func scanSubscription(row pgx.Row) (*domain.Subscription, error) {
	var (
		sub         domain.Subscription
		provider    string
		purchasedAt time.Time
		expiresAt   sql.NullTime
		cancelledAt sql.NullTime
		lastEvent   sql.NullString
		updatedAt   sql.NullInt64
	)

	err := row.Scan(
		&sub.ID,
		&sub.UserID,
		&sub.OriginalTxID,
		&sub.ProductID,
		&provider,
		&purchasedAt,
		&expiresAt,
		&cancelledAt,
		&sub.IsTrialPeriod,
		&lastEvent,
		&sub.CreatedAt,
		&updatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrSubscriptionNotFound
	}
	if err != nil {
		return nil, err
	}

	sub.Provider = domain.NormalizeProvider(provider)
	sub.PurchasedAt = purchasedAt.UTC()
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		sub.ExpiresAt = &t
	}
	if cancelledAt.Valid {
		t := cancelledAt.Time.UTC()
		sub.CancelledAt = &t
	}
	if lastEvent.Valid {
		sub.LastWebhookEventType = lastEvent.String
	}
	if updatedAt.Valid {
		sub.UpdatedAt = updatedAt.Int64
	}
	return &sub, nil
}

const selectSubCols = `
	SELECT id,
	       user_id,
	       rc_original_transaction_id,
	       rc_product_identifier,
	       provider,
	       purchased_at,
	       expires_at,
	       cancelled_at,
	       is_trial_period,
	       last_webhook_event_type,
	       created_at,
	       updated_at
	FROM subscriptions
`

func (r *SubscriptionRepo) GetActiveByUserID(ctx context.Context, userID int64) (*domain.Subscription, error) {
	const query = selectSubCols + `
		WHERE user_id = $1
		  AND (expires_at IS NULL OR expires_at > (NOW() AT TIME ZONE 'UTC'))
		ORDER BY purchased_at DESC
		LIMIT 1
	`
	return scanSubscription(r.pool.QueryRow(ctx, query, userID))
}

func (r *SubscriptionRepo) ListByUserID(ctx context.Context, userID int64) ([]domain.Subscription, error) {
	const query = selectSubCols + `
		WHERE user_id = $1
		ORDER BY purchased_at DESC
	`
	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.Subscription{}
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sub)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *SubscriptionRepo) GetByOriginalTxID(ctx context.Context, originalTxID string) (*domain.Subscription, error) {
	const query = selectSubCols + `
		WHERE rc_original_transaction_id = $1
		LIMIT 1
	`
	return scanSubscription(r.pool.QueryRow(ctx, query, originalTxID))
}

// Upsert idempotently creates or updates a subscription keyed by rc_original_transaction_id.
// Per Appraisal Finding #4:
// - preserves existing expires_at / purchased_at via COALESCE when absent in an incoming event
// - clears cancelled_at ONLY when input.ClearCancelledAt is true; sets when non-nil; preserves otherwise.
func (r *SubscriptionRepo) Upsert(ctx context.Context, input domain.UpsertSubscriptionInput) (*domain.Subscription, error) {
	txID := strings.TrimSpace(input.OriginalTxID)
	if input.UserID <= 0 || txID == "" {
		return nil, fmt.Errorf("%w: user_id and original_tx_id are required", domain.ErrInvalidInput)
	}
	nowUnix := input.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().UTC().Unix()
	}
	nowNaive := time.Unix(nowUnix, 0).UTC()

	actor := domain.TruncateAuditActor(input.Actor, domain.MaxAuditActorRunes)
	if actor == "" {
		actor = "billing-service"
	}

	provider := domain.NormalizeProvider(input.Provider)
	productID := strings.TrimSpace(input.ProductID)

	var purchasedForInsert time.Time
	var purchasedForUpdate sql.NullTime
	if input.PurchasedAt != nil {
		p := input.PurchasedAt.UTC()
		purchasedForInsert = p
		purchasedForUpdate = sql.NullTime{Time: p, Valid: true}
	} else {
		purchasedForInsert = nowNaive
	}

	var expiresVal sql.NullTime
	if input.ExpiresAt != nil {
		expiresVal = sql.NullTime{Time: input.ExpiresAt.UTC(), Valid: true}
	}

	var cancelledVal sql.NullTime
	if input.CancelledAt != nil {
		cancelledVal = sql.NullTime{Time: input.CancelledAt.UTC(), Valid: true}
	}

	var lastEventVal sql.NullString
	if ev := strings.TrimSpace(input.LastWebhookEventType); ev != "" {
		lastEventVal = sql.NullString{String: ev, Valid: true}
	}

	const query = `
		INSERT INTO subscriptions (
			user_id,
			rc_original_transaction_id,
			rc_product_identifier,
			provider,
			purchased_at,
			expires_at,
			cancelled_at,
			is_trial_period,
			last_webhook_event_type,
			created_at,
			updated_at,
			created_by,
			last_modified_by
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10, $11, $11
		)
		ON CONFLICT (rc_original_transaction_id) DO UPDATE SET
			rc_product_identifier   = COALESCE(NULLIF(EXCLUDED.rc_product_identifier, ''), subscriptions.rc_product_identifier),
			provider                = COALESCE(NULLIF(EXCLUDED.provider, ''), subscriptions.provider),
			purchased_at            = COALESCE($12, subscriptions.purchased_at),
			expires_at              = COALESCE(EXCLUDED.expires_at, subscriptions.expires_at),
			cancelled_at            = CASE
			                              WHEN $13 THEN NULL
			                              WHEN EXCLUDED.cancelled_at IS NOT NULL THEN EXCLUDED.cancelled_at
			                              ELSE subscriptions.cancelled_at
			                          END,
			is_trial_period         = EXCLUDED.is_trial_period,
			last_webhook_event_type = COALESCE(EXCLUDED.last_webhook_event_type, subscriptions.last_webhook_event_type),
			updated_at              = EXCLUDED.updated_at,
			last_modified_by        = EXCLUDED.last_modified_by
		RETURNING id,
		          user_id,
		          rc_original_transaction_id,
		          rc_product_identifier,
		          provider,
		          purchased_at,
		          expires_at,
		          cancelled_at,
		          is_trial_period,
		          last_webhook_event_type,
		          created_at,
		          updated_at
	`
	return scanSubscription(r.pool.QueryRow(
		ctx,
		query,
		input.UserID,
		txID,
		productID,
		provider,
		purchasedForInsert,
		expiresVal,
		cancelledVal,
		input.IsTrialPeriod,
		lastEventVal,
		nowUnix,
		actor,
		purchasedForUpdate,
		input.ClearCancelledAt,
	))
}
