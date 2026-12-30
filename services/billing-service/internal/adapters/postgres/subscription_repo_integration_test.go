//go:build integration

package postgres

import (
	"context"
	_ "embed"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/testkit"
)

//go:embed testdata/schema.sql
var subscriptionsSchemaSQL string

func TestSubscriptionRepo_PostgresIntegrationAndSimpleProtocol(t *testing.T) {
	ctx := context.Background()
	connURL := testkit.StartPostgres(t, subscriptionsSchemaSQL)

	repo, err := NewSubscriptionRepo(ctx, connURL)
	if err != nil {
		t.Fatalf("NewSubscriptionRepo failed: %v", err)
	}
	defer repo.Close()

	// Verify INC-010 config invariant directly on pgxpool.
	if got := repo.pool.Config().ConnConfig.DefaultQueryExecMode; got != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("expected QueryExecModeSimpleProtocol (INC-010), got %v", got)
	}

	// 1. User with no subscription -> ErrSubscriptionNotFound
	if _, err := repo.GetActiveByUserID(ctx, 999); !errors.Is(err, domain.ErrSubscriptionNotFound) {
		t.Fatalf("expected ErrSubscriptionNotFound, got %v", err)
	}

	// 2. Expired subscription only -> ErrSubscriptionNotFound
	_, err = repo.pool.Exec(ctx, `
		INSERT INTO subscriptions (user_id, rc_original_transaction_id, rc_product_identifier, provider, purchased_at, expires_at, is_trial_period)
		VALUES (10, 'tx_expired', 'pro_monthly', 'STRIPE', (NOW() AT TIME ZONE 'UTC') - INTERVAL '60 days', (NOW() AT TIME ZONE 'UTC') - INTERVAL '1 day', false)
	`)
	if err != nil {
		t.Fatalf("seed expired subscription: %v", err)
	}
	if _, err := repo.GetActiveByUserID(ctx, 10); !errors.Is(err, domain.ErrSubscriptionNotFound) {
		t.Fatalf("expected ErrSubscriptionNotFound for expired sub, got %v", err)
	}

	// 3. Multiple active subscriptions -> newest purchased_at DESC wins; trial status mapped cleanly
	_, err = repo.pool.Exec(ctx, `
		INSERT INTO subscriptions (user_id, rc_original_transaction_id, rc_product_identifier, provider, purchased_at, expires_at, is_trial_period)
		VALUES
		(20, 'tx_old', 'pro_monthly', 'apple', (NOW() AT TIME ZONE 'UTC') - INTERVAL '10 days', (NOW() AT TIME ZONE 'UTC') + INTERVAL '20 days', false),
		(20, 'tx_new', 'pro_annual', 'stripe', (NOW() AT TIME ZONE 'UTC') - INTERVAL '1 day', (NOW() AT TIME ZONE 'UTC') + INTERVAL '364 days', true)
	`)
	if err != nil {
		t.Fatalf("seed active subscriptions: %v", err)
	}
	got, err := repo.GetActiveByUserID(ctx, 20)
	if err != nil {
		t.Fatalf("GetActiveByUserID(20) failed: %v", err)
	}
	if got.Plan != "pro_annual" || got.Provider != "STRIPE" || got.Status != "TRIAL" || got.ExpiresAt == "" {
		t.Fatalf("unexpected newest trial subscription: %+v", got)
	}

	// 4. Null expires_at lifetime subscription -> Status ACTIVE, ExpiresAt ""
	_, err = repo.pool.Exec(ctx, `
		INSERT INTO subscriptions (user_id, rc_original_transaction_id, rc_product_identifier, provider, purchased_at, expires_at, is_trial_period)
		VALUES (30, 'tx_life', 'pro_lifetime', 'local', (NOW() AT TIME ZONE 'UTC'), NULL, false)
	`)
	if err != nil {
		t.Fatalf("seed lifetime subscription: %v", err)
	}
	life, err := repo.GetActiveByUserID(ctx, 30)
	if err != nil {
		t.Fatalf("GetActiveByUserID(30) failed: %v", err)
	}
	if life.Plan != "pro_lifetime" || life.Provider != "LOCAL" || life.Status != "ACTIVE" || life.ExpiresAt != "" {
		t.Fatalf("unexpected lifetime subscription: %+v", life)
	}

	// 5. Deterministic INC-010 proof: 0 server-side prepared statements after repeated queries!
	for i := 0; i < 5; i++ {
		if _, err := repo.GetActiveByUserID(ctx, 20); err != nil {
			t.Fatalf("repeated GetActiveByUserID[%d] failed: %v", i, err)
		}
	}
	var preparedCount int
	if err := repo.pool.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements`).Scan(&preparedCount); err != nil {
		t.Fatalf("query pg_prepared_statements failed: %v", err)
	}
	if preparedCount != 0 {
		t.Fatalf("expected 0 pg_prepared_statements under SimpleProtocol (INC-010), got %d", preparedCount)
	}
}
