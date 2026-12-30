//go:build integration

package postgres

import (
	"context"
	_ "embed"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/testkit"
)

//go:embed testdata/schema.sql
var usersSchemaSQL string

func TestUserRepo_PostgresIntegrationAndSimpleProtocol(t *testing.T) {
	ctx := context.Background()
	connURL := testkit.StartPostgres(t, usersSchemaSQL)

	repo, err := NewUserRepo(ctx, connURL)
	if err != nil {
		t.Fatalf("NewUserRepo failed: %v", err)
	}
	defer repo.Close()

	// Verify INC-010 config invariant directly on pgxpool.
	if got := repo.pool.Config().ConnConfig.DefaultQueryExecMode; got != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("expected QueryExecModeSimpleProtocol (INC-010), got %v", got)
	}

	// 1. Create & case-insensitive GetByEmail
	created, err := repo.Create(ctx, &domain.User{
		Email:         "Ada@Discareer.co.uk",
		FirstName:     "Ada",
		LastName:      "Lovelace",
		FirebaseID:    "fb_ada_1",
		AcceptedTerms: true,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if created.ID <= 0 || created.SubscriptionStatus != "FREE" {
		t.Fatalf("unexpected created user: %+v", created)
	}

	// 2. Duplicate email -> ErrUserAlreadyExists (23505)
	if _, err := repo.Create(ctx, &domain.User{
		Email:      "ada@discareer.co.uk",
		FirebaseID: "fb_ada_dup",
	}); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("expected ErrUserAlreadyExists, got %v", err)
	}

	// 3. Lookup by email (case-insensitive), ID, FirebaseID
	byEmail, err := repo.GetByEmail(ctx, "ADA@DISCAREER.CO.UK")
	if err != nil || byEmail.ID != created.ID {
		t.Fatalf("GetByEmail failed: user=%+v err=%v", byEmail, err)
	}
	byFB, err := repo.GetByFirebaseID(ctx, "fb_ada_1")
	if err != nil || byFB.ID != created.ID {
		t.Fatalf("GetByFirebaseID failed: user=%+v err=%v", byFB, err)
	}

	// 4. UpdateFirebaseID + Stripe lookup
	if err := repo.UpdateFirebaseID(ctx, created.ID, "fb_ada_2"); err != nil {
		t.Fatalf("UpdateFirebaseID failed: %v", err)
	}
	if _, err := repo.pool.Exec(ctx, `UPDATE users SET stripe_customer_id = 'cus_test_1', subscription_status = 'pro' WHERE id = $1`, created.ID); err != nil {
		t.Fatalf("update stripe_customer_id failed: %v", err)
	}
	byStripe, err := repo.GetByStripeCustomerID(ctx, "cus_test_1")
	if err != nil || byStripe.FirebaseID != "fb_ada_2" || byStripe.SubscriptionStatus != "PRO" {
		t.Fatalf("GetByStripeCustomerID unexpected: user=%+v err=%v", byStripe, err)
	}

	// 5. Soft-deleted user hidden from active lookups, visible via GetByEmailIncludingDeleted
	if _, err := repo.pool.Exec(ctx, `UPDATE users SET status = 'deleted', deleted_at = NOW() AT TIME ZONE 'UTC', deleted_by = 'self' WHERE id = $1`, created.ID); err != nil {
		t.Fatalf("soft delete failed: %v", err)
	}
	if _, err := repo.GetByID(ctx, created.ID); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound for soft-deleted user, got %v", err)
	}
	inclDel, err := repo.GetByEmailIncludingDeleted(ctx, "ada@discareer.co.uk")
	if err != nil || inclDel.DeletedAt == nil || inclDel.DeletedBy != "self" {
		t.Fatalf("GetByEmailIncludingDeleted failed: user=%+v err=%v", inclDel, err)
	}

	// 6. RestoreActive and ResetAndRestore
	if err := repo.RestoreActive(ctx, created.ID); err != nil {
		t.Fatalf("RestoreActive failed: %v", err)
	}
	restored, err := repo.GetByID(ctx, created.ID)
	if err != nil || restored.DeletedAt != nil || restored.Status != "active" {
		t.Fatalf("unexpected restored user: %+v err=%v", restored, err)
	}
	if err := repo.ResetAndRestore(ctx, created.ID); err != nil {
		t.Fatalf("ResetAndRestore failed: %v", err)
	}
	reset, err := repo.GetByID(ctx, created.ID)
	if err != nil || reset.SubscriptionStatus != "FREE" || reset.StripeCustomerID != "" {
		t.Fatalf("unexpected reset user: %+v err=%v", reset, err)
	}

	// 7. Deterministic INC-010 proof: run repeated queries and verify 0 server-side prepared statements!
	for i := 0; i < 5; i++ {
		if _, err := repo.GetByID(ctx, created.ID); err != nil {
			t.Fatalf("repeated GetByID[%d] failed: %v", i, err)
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
