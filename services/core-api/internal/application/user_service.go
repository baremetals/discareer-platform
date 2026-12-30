package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/events"
)

type UserService struct {
	users           ports.UserRepository
	devices         ports.UserDeviceRepository
	identity        ports.IdentityProvider
	events          ports.EventPublisher
	adminAlertEmail string
	nowFunc         func() time.Time
}

func NewUserService(
	users ports.UserRepository,
	devices ports.UserDeviceRepository,
	identity ports.IdentityProvider,
	events ports.EventPublisher,
	adminAlertEmail string,
) *UserService {
	return &UserService{
		users:           users,
		devices:         devices,
		identity:        identity,
		events:          events,
		adminAlertEmail: strings.TrimSpace(adminAlertEmail),
		nowFunc:         func() time.Time { return time.Now().UTC() },
	}
}

func (s *UserService) GetMe(ctx context.Context, firebaseUID, deviceID string) (*domain.User, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	user, err := s.users.GetMeWithDetails(ctx, firebaseUID, strings.TrimSpace(deviceID))
	if err != nil {
		return nil, err
	}
	if user.ProfileID == nil {
		pid, err := s.users.EnsureMasterProfile(ctx, user)
		if err != nil {
			return nil, fmt.Errorf("ensure master profile: %w", err)
		}
		user.ProfileID = &pid
	}
	return user, nil
}

func (s *UserService) UpdateMe(ctx context.Context, firebaseUID string, patch domain.UserPatch) (*domain.User, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	if patch.IsEmpty() {
		return nil, fmt.Errorf("%w: at least one field must be provided", domain.ErrInvalidInput)
	}

	existing, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}

	oldEmail := strings.ToLower(strings.TrimSpace(existing.Email))
	newEmail := oldEmail
	emailChanged := false
	if patch.Email != nil {
		norm := strings.ToLower(strings.TrimSpace(*patch.Email))
		if norm == "" || !strings.Contains(norm, "@") {
			return nil, fmt.Errorf("%w: invalid email address", domain.ErrInvalidInput)
		}
		patch.Email = &norm
		if norm != oldEmail {
			other, lookupErr := s.users.GetByEmailIncludingDeleted(ctx, norm)
			if lookupErr == nil && other != nil && other.ID != existing.ID {
				return nil, domain.ErrUserAlreadyExists
			}
			if lookupErr != nil && !errors.Is(lookupErr, domain.ErrUserNotFound) {
				return nil, lookupErr
			}
			// Firebase-first email update before touching Postgres so DB never diverges.
			if err := s.identity.UpdateEmail(ctx, existing.FirebaseID, norm); err != nil {
				return nil, fmt.Errorf("%w: %v", domain.ErrUpstreamIdentity, err)
			}
			newEmail = norm
			emailChanged = true
		}
	}

	newFirst := existing.FirstName
	if patch.FirstName != nil {
		trimmed := strings.TrimSpace(*patch.FirstName)
		patch.FirstName = &trimmed
		newFirst = trimmed
	}
	newLast := existing.LastName
	if patch.LastName != nil {
		trimmed := strings.TrimSpace(*patch.LastName)
		patch.LastName = &trimmed
		newLast = trimmed
	}

	fullName := strings.TrimSpace(newFirst + " " + newLast)
	actor := domain.TruncateAuditActor(fullName, domain.MaxAuditActorRunes)
	syncProfile := emailChanged || newFirst != existing.FirstName || newLast != existing.LastName

	updated, err := s.users.UpdateUserAndSyncProfile(
		ctx,
		existing.ID,
		patch,
		syncProfile,
		fullName,
		newEmail,
		actor,
		s.nowFunc().Unix(),
	)
	if err != nil {
		if emailChanged {
			if rollbackErr := s.identity.UpdateEmail(ctx, existing.FirebaseID, oldEmail); rollbackErr != nil {
				slog.Error("CRITICAL: failed compensating Firebase UpdateEmail after DB failure",
					"user_id", existing.ID, "firebase_id", existing.FirebaseID, "db_err", err, "firebase_err", rollbackErr)
			}
		}
		return nil, err
	}

	if updated.ProfileID == nil {
		pid, ensureErr := s.users.EnsureMasterProfile(ctx, updated)
		if ensureErr != nil {
			return nil, fmt.Errorf("ensure master profile: %w", ensureErr)
		}
		updated.ProfileID = &pid
	}

	if emailChanged && s.events != nil {
		displayName := updated.FirstName
		if displayName == "" {
			displayName = "there"
		}
		if err := s.events.PublishLifecycleEmailRequested(ctx, events.LifecycleEmailRequested{
			Email:     oldEmail,
			Name:      displayName,
			Subject:   "Your discareer email address was changed",
			Title:     "Email address updated",
			Preheader: "Security alert for your discareer account",
			BodyText:  fmt.Sprintf("Your discareer account email was updated to %s. If you did not make this change, please contact support immediately.", newEmail),
		}); err != nil {
			slog.Error("failed to publish email-change alert to old email", "user_id", updated.ID, "err", err)
		}
		if err := s.events.PublishLifecycleEmailRequested(ctx, events.LifecycleEmailRequested{
			Email:     newEmail,
			Name:      displayName,
			Subject:   "Your discareer email address has been confirmed",
			Title:     "Email address confirmed",
			Preheader: "Your new discareer email is active",
			BodyText:  "Your discareer account email address has been updated successfully.",
		}); err != nil {
			slog.Error("failed to publish email-change confirmation to new email", "user_id", updated.ID, "err", err)
		}
	}

	return updated, nil
}

func (s *UserService) DeleteMe(ctx context.Context, firebaseUID string) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return domain.ErrUnauthorized
	}

	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return err
	}

	// Deterministic Firebase-first ordering: never hold a Postgres tx across a Firebase RPC.
	if err := s.identity.DisableUser(ctx, user.FirebaseID); err != nil {
		return fmt.Errorf("%w: disable firebase user: %v", domain.ErrUpstreamIdentity, err)
	}

	now := s.nowFunc()
	deletedBy := user.FullName()
	if deletedBy == "" {
		deletedBy = user.Email
	}
	actor := domain.TruncateAuditActor(deletedBy, domain.MaxAuditActorRunes)

	if err := s.users.SoftDelete(ctx, user.ID, deletedBy, actor, now.Unix()); err != nil {
		if reenableErr := s.identity.EnableUser(ctx, user.FirebaseID); reenableErr != nil {
			slog.Error("CRITICAL: failed compensating Firebase EnableUser after SoftDelete failure",
				"user_id", user.ID, "firebase_id", user.FirebaseID, "db_err", err, "firebase_err", reenableErr)
		}
		return err
	}

	if s.events != nil {
		if err := s.events.PublishUserDeleted(ctx, events.UserDeleted{
			UserID:           user.ID,
			FirebaseID:       user.FirebaseID,
			Email:            user.Email,
			StripeCustomerID: user.StripeCustomerID,
			DeletedAt:        now,
		}); err != nil {
			slog.Error("failed to publish user.deleted event", "user_id", user.ID, "err", err)
		}

		firstName := user.FirstName
		if firstName == "" {
			firstName = "there"
		}
		if err := s.events.PublishLifecycleEmailRequested(ctx, events.LifecycleEmailRequested{
			Email:     user.Email,
			Name:      firstName,
			Subject:   "Your discareer account has been deleted",
			Title:     "Account scheduled for deletion",
			Preheader: "You can restore your discareer account within 90 days",
			BodyText:  "Your discareer account has been deactivated. Your data is retained for 90 days in case you choose to restore your account.",
		}); err != nil {
			slog.Error("failed to publish user deletion email", "user_id", user.ID, "err", err)
		}

		if s.adminAlertEmail != "" {
			if err := s.events.PublishLifecycleEmailRequested(ctx, events.LifecycleEmailRequested{
				Email:     s.adminAlertEmail,
				Name:      "discareer Admin",
				Subject:   "Account deletion alert — discareer",
				Title:     "User account deleted",
				Preheader: "A user deleted their discareer account",
				BodyText:  fmt.Sprintf("User %s (%s) deleted their discareer account.", deletedBy, user.Email),
			}); err != nil {
				slog.Error("failed to publish admin account deletion alert", "user_id", user.ID, "err", err)
			}
		}
	}

	return nil
}

func (s *UserService) UpdateDeviceSettings(ctx context.Context, firebaseUID string, patch domain.DeviceSettingsPatch) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return domain.ErrUnauthorized
	}
	patch.DeviceID = strings.TrimSpace(patch.DeviceID)
	if patch.DeviceID == "" {
		return fmt.Errorf("%w: deviceId is required", domain.ErrInvalidInput)
	}

	user, err := s.users.GetByFirebaseID(ctx, firebaseUID)
	if err != nil {
		return err
	}

	actor := domain.TruncateAuditActor(user.FullName(), domain.MaxAuditActorRunes)
	_, err = s.devices.UpsertDevice(ctx, user.ID, patch, actor, s.nowFunc().Unix())
	return err
}

func (s *UserService) GetCompletionStatus(ctx context.Context, firebaseUID string) (*domain.CompletionStatus, error) {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil, domain.ErrUnauthorized
	}
	summary, err := s.users.GetCompletionSummary(ctx, firebaseUID)
	if err != nil {
		return nil, err
	}
	status := domain.BuildCompletionStatus(*summary)
	return &status, nil
}

func (s *UserService) HandleCompletionEvent(ctx context.Context, evt events.UserCompletionUpdated) error {
	if evt.UserID <= 0 {
		return fmt.Errorf("%w: userId must be positive", domain.ErrInvalidInput)
	}
	if !domain.IsValidCompletionFlag(evt.Flag) {
		return fmt.Errorf("%w: %q", domain.ErrUnknownCompletionFlag, evt.Flag)
	}
	return s.users.SetCompletionFlag(ctx, evt.UserID, evt.Flag, evt.Completed, s.nowFunc().Unix())
}
