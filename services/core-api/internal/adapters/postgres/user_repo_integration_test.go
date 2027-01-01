//go:build integration

package postgres

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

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

	// 1. Create & case-insensitive GetByEmail (Unix INTEGER created_at/updated_at + VARCHAR(50) audit cols)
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
	if created.ID <= 0 || created.SubscriptionStatus != "free" || created.CreatedAt <= 0 {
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
	if err != nil || byStripe.FirebaseID != "fb_ada_2" || byStripe.SubscriptionStatus != "pro" {
		t.Fatalf("GetByStripeCustomerID unexpected: user=%+v err=%v", byStripe, err)
	}

	// 5. Concurrent JIT EnsureMasterProfile (8 goroutines -> strictly 1 profile row, same ID)
	const workers = 8
	ids := make([]int64, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ids[idx], errs[idx] = repo.EnsureMasterProfile(ctx, byStripe)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("EnsureMasterProfile[%d] error: %v", i, errs[i])
		}
		if ids[i] != ids[0] || ids[i] <= 0 {
			t.Fatalf("expected identical positive profile ID across concurrent calls, got %v", ids)
		}
	}
	profileID := ids[0]

	// Seed a work_experience row to prove UpdateUserAndSyncProfile never touches child tables
	if _, err := repo.pool.Exec(ctx, `
		INSERT INTO work_experiences (profile_id, company_name, job_title, created_at, updated_at, created_by, last_modified_by)
		VALUES ($1, 'Analytical Engines Ltd', 'Principal Engineer', $2, $2, 'system', 'system')
	`, profileID, time.Now().UTC().Unix()); err != nil {
		t.Fatalf("insert work_experience: %v", err)
	}

	// 6. UpdateUserAndSyncProfile with >50-char name (tests VARCHAR(50) audit truncation!) + profile sync
	longFirst := strings.Repeat("A", 35)
	longLast := strings.Repeat("B", 30)
	newEmail := "ada.updated@discareer.co.uk"
	avatar := "https://cdn.discareer.co.uk/ada.png"
	onboarded := true
	updated, err := repo.UpdateUserAndSyncProfile(ctx, created.ID, domain.UserPatch{
		Email:            &newEmail,
		FirstName:        &longFirst,
		LastName:         &longLast,
		Avatar:           &avatar,
		HasUserOnboarded: &onboarded,
	}, true, longFirst+" "+longLast, newEmail, longFirst+" "+longLast, time.Now().UTC().Unix())
	if err != nil {
		t.Fatalf("UpdateUserAndSyncProfile failed: %v", err)
	}
	if updated.Email != newEmail || !updated.HasUserOnboarded || updated.ProfileID == nil || *updated.ProfileID != profileID {
		t.Fatalf("unexpected updated user: %+v", updated)
	}

	var syncedName, syncedEmail string
	if err := repo.pool.QueryRow(ctx, `SELECT full_name, email FROM user_profiles WHERE id = $1`, profileID).Scan(&syncedName, &syncedEmail); err != nil {
		t.Fatalf("query synced profile: %v", err)
	}
	if syncedName != longFirst+" "+longLast || syncedEmail != newEmail {
		t.Fatalf("profile not synced properly: name=%q email=%q", syncedName, syncedEmail)
	}
	var workCount int
	if err := repo.pool.QueryRow(ctx, `SELECT count(*) FROM work_experiences WHERE profile_id = $1`, profileID).Scan(&workCount); err != nil || workCount != 1 {
		t.Fatalf("work_experiences modified unexpectedly: count=%d err=%v", workCount, err)
	}

	// 7. Concurrent UpsertDevice (6 goroutines -> strictly 1 row) + GetMeWithDetails LEFT JOIN
	devType := "ios"
	fcm1 := "fcm-token-1"
	const devWorkers = 6
	var devWG sync.WaitGroup
	devErrs := make([]error, devWorkers)
	for i := 0; i < devWorkers; i++ {
		devWG.Add(1)
		go func(idx int) {
			defer devWG.Done()
			_, devErrs[idx] = repo.UpsertDevice(ctx, created.ID, domain.DeviceSettingsPatch{
				DeviceID:   "dev-iphone-1",
				DeviceType: &devType,
				FCMToken:   &fcm1,
				Settings:   map[string]any{"theme": "dark"},
			}, longFirst+" "+longLast, time.Now().UTC().Unix())
		}(i)
	}
	devWG.Wait()
	for i, e := range devErrs {
		if e != nil {
			t.Fatalf("UpsertDevice[%d] failed: %v", i, e)
		}
	}
	var devRowCount int
	if err := repo.pool.QueryRow(ctx, `SELECT count(*) FROM user_devices WHERE user_id = $1 AND device_id = 'dev-iphone-1'`, created.ID).Scan(&devRowCount); err != nil || devRowCount != 1 {
		t.Fatalf("expected strictly 1 user_devices row, got %d (err=%v)", devRowCount, err)
	}

	me, err := repo.GetMeWithDetails(ctx, "fb_ada_2", "dev-iphone-1")
	if err != nil {
		t.Fatalf("GetMeWithDetails failed: %v", err)
	}
	if me.ProfileID == nil || *me.ProfileID != profileID || me.Device == nil || me.Device.DeviceID != "dev-iphone-1" {
		t.Fatalf("unexpected GetMeWithDetails result: %+v", me)
	}

	// 8. SetCompletionFlag handles JSON null safely AND preserves existing user_metadata keys
	if _, err := repo.pool.Exec(ctx, `UPDATE users SET user_metadata = 'null'::jsonb WHERE id = $1`, created.ID); err != nil {
		t.Fatalf("seed json null metadata: %v", err)
	}
	if err := repo.SetCompletionFlag(ctx, created.ID, domain.CompletionFlagAssessment, true, time.Now().UTC().Unix()); err != nil {
		t.Fatalf("SetCompletionFlag over json null failed: %v", err)
	}
	if _, err := repo.pool.Exec(ctx, `UPDATE users SET user_metadata = '{"completionFlags":null,"autofill":{"github_url":"https://github.com/ada"}}'::jsonb WHERE id = $1`, created.ID); err != nil {
		t.Fatalf("seed null completionFlags + autofill metadata: %v", err)
	}
	if err := repo.SetCompletionFlag(ctx, created.ID, domain.CompletionFlagApplications, true, time.Now().UTC().Unix()); err != nil {
		t.Fatalf("SetCompletionFlag failed: %v", err)
	}
	if _, err := repo.pool.Exec(ctx, `
		INSERT INTO cv_versions (profile_id, shareable_link_id, version_name, created_at, updated_at, created_by, last_modified_by)
		VALUES ($1, '11111111-1111-1111-1111-111111111111', 'Main CV', $2, $2, 'system', 'system')
	`, profileID, time.Now().UTC().Unix()); err != nil {
		t.Fatalf("insert cv_version: %v", err)
	}
	summary, err := repo.GetCompletionSummary(ctx, "fb_ada_2")
	if err != nil {
		t.Fatalf("GetCompletionSummary failed: %v", err)
	}
	if !summary.HasAvatar || !summary.HasProfileData || !summary.HasCVVersions || !summary.Flags[domain.CompletionFlagApplications] {
		t.Fatalf("unexpected completion summary: %+v", summary)
	}
	refreshed, err := repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID after SetCompletionFlag: %v", err)
	}
	if _, ok := refreshed.UserMetadata["autofill"]; !ok {
		t.Fatalf("SetCompletionFlag clobbered existing autofill metadata: %+v", refreshed.UserMetadata)
	}

	// 9. SoftDelete hides user from active lookups, sets cancelled, visible via GetByEmailIncludingDeleted
	if err := repo.SoftDelete(ctx, created.ID, "Ada Lovelace", "Ada Lovelace", time.Now().UTC().Unix()); err != nil {
		t.Fatalf("SoftDelete failed: %v", err)
	}
	if err := repo.SoftDelete(ctx, created.ID, "Ada Lovelace", "Ada Lovelace", time.Now().UTC().Unix()); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound on second SoftDelete, got %v", err)
	}
	if _, err := repo.GetByID(ctx, created.ID); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound for soft-deleted user, got %v", err)
	}
	inclDel, err := repo.GetByEmailIncludingDeleted(ctx, newEmail)
	if err != nil || inclDel.DeletedAt == nil || inclDel.DeletedBy != "Ada Lovelace" || inclDel.SubscriptionStatus != "cancelled" {
		t.Fatalf("GetByEmailIncludingDeleted failed: user=%+v err=%v", inclDel, err)
	}

	// 10. RestoreActive and ResetAndRestore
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
	if err != nil || reset.SubscriptionStatus != "free" || reset.StripeCustomerID != "" {
		t.Fatalf("unexpected reset user: %+v err=%v", reset, err)
	}

	// 11. Deterministic INC-010 proof: run repeated queries and verify 0 server-side prepared statements!
	for i := 0; i < 5; i++ {
		if _, err := repo.GetMeWithDetails(ctx, "fb_ada_2", "dev-iphone-1"); err != nil {
			t.Fatalf("repeated GetMeWithDetails[%d] failed: %v", i, err)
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

func TestUserRepo_Integration_UpdateBilling(t *testing.T) {
	ctx := context.Background()
	dbURL := testkit.StartPostgres(t, usersSchemaSQL)

	repo, err := NewUserRepo(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewUserRepo: %v", err)
	}
	t.Cleanup(repo.Close)

	created, err := repo.Create(ctx, &domain.User{
		Email:        "billing-int@discareer.co.uk",
		FirstName:    "Ada",
		LastName:     "Lovelace",
		FirebaseID:   "fb_billing_int",
		Status:       domain.UserStatusActive,
		UserMetadata: domain.BuildOnboardingMetadata("studentCampaign", "grad_scheme"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	reloaded, err := repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID after Create: %v", err)
	}
	if reloaded.UserMetadata["onboarding_channel"] != "student_campaign" || reloaded.UserMetadata["onboarding_intent"] != "grad_scheme" {
		t.Fatalf("expected persisted user_metadata JSONB, got %+v", reloaded.UserMetadata)
	}

	updated, err := repo.UpdateBilling(ctx, created.ID, "past_due", "cus_int_123", "billing-service", 1768046400)
	if err != nil {
		t.Fatalf("UpdateBilling: %v", err)
	}
	if updated.SubscriptionStatus != "past_due" || updated.StripeCustomerID != "cus_int_123" {
		t.Fatalf("unexpected updated user: status=%q stripe=%q", updated.SubscriptionStatus, updated.StripeCustomerID)
	}

	// Partial update preserves stripe_customer_id
	updated, err = repo.UpdateBilling(ctx, created.ID, "free", "", "billing-service", 1768046500)
	if err != nil {
		t.Fatalf("UpdateBilling partial: %v", err)
	}
	if updated.SubscriptionStatus != "free" || updated.StripeCustomerID != "cus_int_123" {
		t.Fatalf("expected stripe_customer_id preserved, got status=%q stripe=%q", updated.SubscriptionStatus, updated.StripeCustomerID)
	}

	// Soft-deleted user returns ErrUserNotFound
	if err := repo.SoftDelete(ctx, created.ID, "self", "ada", 1768046600); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	if _, err := repo.UpdateBilling(ctx, created.ID, "pro", "", "billing-service", 1768046700); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound for soft-deleted user, got %v", err)
	}
}
