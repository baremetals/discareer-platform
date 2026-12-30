package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/events"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestUserService_GetMe_JITProfileAndDevice(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewUserRepo()
	created, err := repo.Create(ctx, &domain.User{
		FirebaseID: "fb_no_profile",
		Email:      "newuser@discareer.co.uk",
		FirstName:  "Ada",
		LastName:   "Lovelace",
	})
	if err != nil {
		t.Fatalf("create seed user: %v", err)
	}

	svc := application.NewUserService(repo, repo, newFakeIdentity(), &fakePublisher{}, "admin@discareer.co.uk")

	// Save device settings first
	if err := svc.UpdateDeviceSettings(ctx, created.FirebaseID, domain.DeviceSettingsPatch{
		DeviceID:   "dev-ios-1",
		DeviceType: strPtr("ios"),
		FCMToken:   strPtr("fcm-abc"),
	}); err != nil {
		t.Fatalf("UpdateDeviceSettings: %v", err)
	}

	// GetMe should JIT-create profileId and attach requested device
	me, err := svc.GetMe(ctx, created.FirebaseID, "dev-ios-1")
	if err != nil {
		t.Fatalf("GetMe: %v", err)
	}
	if me.ProfileID == nil || *me.ProfileID <= 0 {
		t.Fatalf("expected JIT ProfileID > 0, got %v", me.ProfileID)
	}
	if me.Device == nil || me.Device.DeviceID != "dev-ios-1" {
		t.Fatalf("expected attached device dev-ios-1, got %+v", me.Device)
	}
}

func TestUserService_UpdateMe_EmailSyncAndFirebaseFailureLeavesDBUntouched(t *testing.T) {
	ctx := context.Background()

	t.Run("firebase failure leaves postgres untouched", func(t *testing.T) {
		repo := memory.NewUserRepo()
		id := newFakeIdentity()
		id.failEmail = true
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "")

		_, err := svc.UpdateMe(ctx, "fb_uid_1", domain.UserPatch{
			Email: strPtr("new@discareer.co.uk"),
		})
		if !errors.Is(err, domain.ErrUpstreamIdentity) {
			t.Fatalf("expected ErrUpstreamIdentity, got %v", err)
		}
		u, _ := repo.GetByFirebaseID(ctx, "fb_uid_1")
		if u.Email != "daniel@discareer.co.uk" {
			t.Fatalf("DB email mutated despite Firebase failure: %q", u.Email)
		}
		if len(pub.lifecycleEmails) != 0 {
			t.Fatalf("expected 0 emails on failure, got %d", len(pub.lifecycleEmails))
		}
	})

	t.Run("email and name change syncs profile and sends 2 lowercase discareer alerts", func(t *testing.T) {
		repo := memory.NewUserRepo()
		id := newFakeIdentity()
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "")

		longFirst := strings.Repeat("A", 40)
		updated, err := svc.UpdateMe(ctx, "fb_uid_1", domain.UserPatch{
			Email:     strPtr("  DANIEL.NEW@discareer.co.uk "),
			FirstName: &longFirst,
			LastName:  strPtr(strings.Repeat("B", 25)),
		})
		if err != nil {
			t.Fatalf("UpdateMe: %v", err)
		}
		if updated.Email != "daniel.new@discareer.co.uk" {
			t.Fatalf("expected normalized email, got %q", updated.Email)
		}
		if id.updatedEmails["fb_uid_1"] != "daniel.new@discareer.co.uk" {
			t.Fatalf("expected Firebase email updated, got %q", id.updatedEmails["fb_uid_1"])
		}
		pName, pEmail, ok := repo.GetProfileSynced(1)
		if !ok || pEmail != "daniel.new@discareer.co.uk" || !strings.HasPrefix(pName, longFirst) {
			t.Fatalf("profile not synced: ok=%v name=%q email=%q", ok, pName, pEmail)
		}
		if len(pub.lifecycleEmails) != 2 {
			t.Fatalf("expected 2 email-change alerts (old + new), got %d", len(pub.lifecycleEmails))
		}
		if pub.lifecycleEmails[0].Email != "daniel@discareer.co.uk" || pub.lifecycleEmails[1].Email != "daniel.new@discareer.co.uk" {
			t.Fatalf("unexpected alert recipients: %+v", pub.lifecycleEmails)
		}
	})

	t.Run("DB failure after Firebase email update rolls back Firebase email", func(t *testing.T) {
		repo := memory.NewUserRepo()
		repo.SetFailUpdate(errors.New("postgres write error"))
		id := newFakeIdentity()
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "")

		if _, err := svc.UpdateMe(ctx, "fb_uid_1", domain.UserPatch{
			Email: strPtr("changed@discareer.co.uk"),
		}); err == nil {
			t.Fatalf("expected DB error")
		}
		if got := id.updatedEmails["fb_uid_1"]; got != "daniel@discareer.co.uk" {
			t.Fatalf("expected Firebase email rolled back to old email, got %q", got)
		}
		if len(pub.lifecycleEmails) != 0 {
			t.Fatalf("expected 0 alert emails when DB commit failed, got %d", len(pub.lifecycleEmails))
		}
	})

	t.Run("empty patch rejected", func(t *testing.T) {
		repo := memory.NewUserRepo()
		svc := application.NewUserService(repo, repo, newFakeIdentity(), &fakePublisher{}, "")
		if _, err := svc.UpdateMe(ctx, "fb_uid_1", domain.UserPatch{}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})
}

func TestUserService_DeleteMe_FirebaseFirstAndCompensatingReenable(t *testing.T) {
	ctx := context.Background()

	t.Run("firebase disable failure prevents DB soft delete", func(t *testing.T) {
		repo := memory.NewUserRepo()
		id := newFakeIdentity()
		id.failDisable = true
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "admin@discareer.co.uk")

		err := svc.DeleteMe(ctx, "fb_uid_1")
		if !errors.Is(err, domain.ErrUpstreamIdentity) {
			t.Fatalf("expected ErrUpstreamIdentity, got %v", err)
		}
		if _, err := repo.GetByFirebaseID(ctx, "fb_uid_1"); err != nil {
			t.Fatalf("user should still be active after Firebase failure: %v", err)
		}
		if len(pub.deleted) != 0 {
			t.Fatalf("expected 0 user.deleted events, got %d", len(pub.deleted))
		}
	})

	t.Run("DB failure after Firebase disable triggers compensating EnableUser", func(t *testing.T) {
		repo := memory.NewUserRepo()
		repo.SetFailSoftDelete(errors.New("db connection lost"))
		id := newFakeIdentity()
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "admin@discareer.co.uk")

		if err := svc.DeleteMe(ctx, "fb_uid_1"); err == nil {
			t.Fatalf("expected error on DB SoftDelete failure")
		}
		if len(id.disabledUIDs) != 1 || id.disabledUIDs[0] != "fb_uid_1" {
			t.Fatalf("expected Firebase DisableUser called once, got %v", id.disabledUIDs)
		}
		if len(id.enabledUIDs) != 1 || id.enabledUIDs[0] != "fb_uid_1" {
			t.Fatalf("expected compensating Firebase EnableUser called once, got %v", id.enabledUIDs)
		}
		if len(pub.deleted) != 0 {
			t.Fatalf("expected 0 user.deleted events on DB failure")
		}
	})

	t.Run("happy path disables Firebase, soft-deletes, publishes user.deleted and 2 emails", func(t *testing.T) {
		repo := memory.NewUserRepo()
		id := newFakeIdentity()
		pub := &fakePublisher{}
		svc := application.NewUserService(repo, repo, id, pub, "admin@discareer.co.uk")

		if err := svc.DeleteMe(ctx, "fb_uid_1"); err != nil {
			t.Fatalf("DeleteMe: %v", err)
		}
		if len(id.disabledUIDs) != 1 || id.disabledUIDs[0] != "fb_uid_1" {
			t.Fatalf("expected Firebase DisableUser called, got %v", id.disabledUIDs)
		}
		if _, err := repo.GetByFirebaseID(ctx, "fb_uid_1"); !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("expected deleted user hidden from GetByFirebaseID, got %v", err)
		}
		if len(pub.deleted) != 1 || pub.deleted[0].UserID != 1 || pub.deleted[0].StripeCustomerID != "cus_seed_1" {
			t.Fatalf("unexpected user.deleted events: %+v", pub.deleted)
		}
		if len(pub.lifecycleEmails) != 2 {
			t.Fatalf("expected 2 deletion emails (user + admin), got %d", len(pub.lifecycleEmails))
		}
	})
}

func TestUserService_DeviceSettingsAndCompletionEvents(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewUserRepo()
	svc := application.NewUserService(repo, repo, newFakeIdentity(), &fakePublisher{}, "")

	if err := svc.UpdateDeviceSettings(ctx, "fb_uid_1", domain.DeviceSettingsPatch{}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for blank deviceId, got %v", err)
	}

	if err := svc.HandleCompletionEvent(ctx, events.UserCompletionUpdated{
		UserID: 1, Flag: "bogus_flag", Completed: true,
	}); !errors.Is(err, domain.ErrUnknownCompletionFlag) {
		t.Fatalf("expected ErrUnknownCompletionFlag, got %v", err)
	}

	if err := svc.HandleCompletionEvent(ctx, events.UserCompletionUpdated{
		UserID: 1, Flag: domain.CompletionFlagApplications, Completed: true,
	}); err != nil {
		t.Fatalf("HandleCompletionEvent: %v", err)
	}
	repo.SetProfileState(1, "Senior Go Engineer", true)
	if _, err := svc.UpdateMe(ctx, "fb_uid_1", domain.UserPatch{
		Avatar:                strPtr("https://cdn.discareer.co.uk/a.png"),
		HasTakenQuestionnaire: boolPtr(true),
	}); err != nil {
		t.Fatalf("UpdateMe: %v", err)
	}

	status, err := svc.GetCompletionStatus(ctx, "fb_uid_1")
	if err != nil {
		t.Fatalf("GetCompletionStatus: %v", err)
	}
	// Completed: upload_cv, create_cv_version, track_application, take_questionnaire, upload_pic => 5/7 = 71%
	if status.Progress != 71 {
		t.Fatalf("got progress %d, want 71 (tasks=%+v)", status.Progress, status.Tasks)
	}
}
