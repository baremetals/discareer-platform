//go:build integration

package postgres

import (
	"context"
	_ "embed"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/testkit"
)

//go:embed testdata/schema.sql
var billingSchemaSQL string

func TestSubscriptionRepo_Integration_UpsertCOALESCEAndSimpleProtocol(t *testing.T) {
	ctx := context.Background()
	dbURL := testkit.StartPostgres(t, billingSchemaSQL)

	repo, err := NewSubscriptionRepo(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewSubscriptionRepo: %v", err)
	}
	t.Cleanup(repo.Close)

	purchased := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	expires := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Second)

	// 0. Defensive input validation rejects invalid user_id / empty original_tx_id
	if _, err := repo.Upsert(ctx, domain.UpsertSubscriptionInput{UserID: 0, OriginalTxID: "rc_tx_invalid"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for user_id=0, got %v", err)
	}
	if _, err := repo.Upsert(ctx, domain.UpsertSubscriptionInput{UserID: 42, OriginalTxID: "   "}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for whitespace original_tx_id, got %v", err)
	}

	// 1. Initial insert
	sub, err := repo.Upsert(ctx, domain.UpsertSubscriptionInput{
		UserID:               42,
		OriginalTxID:         "rc_tx_42",
		ProductID:            "pro_monthly",
		Provider:             "STRIPE",
		PurchasedAt:          &purchased,
		ExpiresAt:            &expires,
		IsTrialPeriod:        false,
		LastWebhookEventType: "INITIAL_PURCHASE",
		Actor:                "billing-service-very-long-actor-name-exceeding-fifty-characters-test",
		NowUnix:              1768046400,
	})
	if err != nil {
		t.Fatalf("initial Upsert: %v", err)
	}
	if sub.Provider != domain.ProviderStripe || sub.ExpiresAt == nil || !sub.ExpiresAt.Equal(expires) {
		t.Fatalf("unexpected inserted sub: %+v", sub)
	}

	// 2. Active lookup returns the active subscription
	active, err := repo.GetActiveByUserID(ctx, 42)
	if err != nil {
		t.Fatalf("GetActiveByUserID: %v", err)
	}
	if active.OriginalTxID != "rc_tx_42" {
		t.Fatalf("got active tx %q, want rc_tx_42", active.OriginalTxID)
	}

	// 3. CANCELLATION without expiration_at_ms MUST preserve existing expires_at & purchased_at (Appraisal Finding #4)
	cancelledAt := time.Now().UTC().Truncate(time.Second)
	sub, err = repo.Upsert(ctx, domain.UpsertSubscriptionInput{
		UserID:               42,
		OriginalTxID:         "rc_tx_42",
		ProductID:            "pro_monthly",
		Provider:             "STRIPE",
		PurchasedAt:          nil,
		ExpiresAt:            nil,
		CancelledAt:          &cancelledAt,
		IsTrialPeriod:        false,
		LastWebhookEventType: "CANCELLATION",
		Actor:                "billing-service",
		NowUnix:              1768046500,
	})
	if err != nil {
		t.Fatalf("cancellation Upsert: %v", err)
	}
	if sub.ExpiresAt == nil || !sub.ExpiresAt.Equal(expires) {
		t.Fatalf("expected expires_at preserved via COALESCE, got %v (want %v)", sub.ExpiresAt, expires)
	}
	if !sub.PurchasedAt.Equal(purchased) {
		t.Fatalf("expected purchased_at preserved via COALESCE, got %v (want %v)", sub.PurchasedAt, purchased)
	}
	if sub.CancelledAt == nil || !sub.CancelledAt.Equal(cancelledAt) {
		t.Fatalf("expected cancelled_at set to %v, got %v", cancelledAt, sub.CancelledAt)
	}

	// 4. EXPIRATION without ClearCancelledAt MUST preserve existing cancelled_at
	sub, err = repo.Upsert(ctx, domain.UpsertSubscriptionInput{
		UserID:               42,
		OriginalTxID:         "rc_tx_42",
		ProductID:            "pro_monthly",
		Provider:             "STRIPE",
		ExpiresAt:            nil,
		ClearCancelledAt:     false,
		LastWebhookEventType: "EXPIRATION",
		Actor:                "billing-service",
		NowUnix:              1768046600,
	})
	if err != nil {
		t.Fatalf("expiration Upsert: %v", err)
	}
	if sub.CancelledAt == nil {
		t.Fatalf("expected cancelled_at preserved on EXPIRATION, got nil")
	}

	// 5. UNCANCELLATION with ClearCancelledAt=true clears cancelled_at
	sub, err = repo.Upsert(ctx, domain.UpsertSubscriptionInput{
		UserID:               42,
		OriginalTxID:         "rc_tx_42",
		ProductID:            "pro_monthly",
		Provider:             "STRIPE",
		ClearCancelledAt:     true,
		LastWebhookEventType: "UNCANCELLATION",
		Actor:                "billing-service",
		NowUnix:              1768046700,
	})
	if err != nil {
		t.Fatalf("uncancellation Upsert: %v", err)
	}
	if sub.CancelledAt != nil {
		t.Fatalf("expected cancelled_at cleared on UNCANCELLATION, got %v", sub.CancelledAt)
	}

	// 6. ListByUserID returns chronological history
	list, err := repo.ListByUserID(ctx, 42)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListByUserID: len=%d, err=%v", len(list), err)
	}

	// 7. INC-010 PgBouncer guard: verify 0 server-side prepared statements on repo.pool
	var prepared int
	if err := repo.pool.QueryRow(ctx, `SELECT COUNT(*) FROM pg_prepared_statements`).Scan(&prepared); err != nil {
		t.Fatalf("query pg_prepared_statements: %v", err)
	}
	if prepared != 0 {
		t.Fatalf("expected 0 prepared statements (INC-010 SimpleProtocol), got %d", prepared)
	}
}
