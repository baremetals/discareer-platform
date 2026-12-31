package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/domain"
	"discareer.co.uk/worker-service/internal/ports"
)

type InAppNotificationService struct {
	store     ports.InAppNotificationStore
	templates ports.NotificationTemplateProvider
}

func NewInAppNotificationService(store ports.InAppNotificationStore, templates ports.NotificationTemplateProvider) *InAppNotificationService {
	return &InAppNotificationService{
		store:     store,
		templates: templates,
	}
}

func (s *InAppNotificationService) ListNotifications(ctx context.Context, firebaseID string, limit int, unreadOnly bool) ([]domain.InAppNotification, error) {
	firebaseID = strings.TrimSpace(firebaseID)
	if firebaseID == "" {
		return nil, &domain.ValidationError{Message: "user firebase id is required"}
	}
	if s.store == nil {
		return nil, domain.ErrStoreNotConfigured
	}
	if limit < 1 || limit > domain.MaxNotificationsLimit {
		limit = domain.DefaultNotificationsLimit
	}
	items, err := s.store.ListByFirebaseID(ctx, firebaseID, limit, unreadOnly)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []domain.InAppNotification{}, nil
	}
	for i := range items {
		if items[i].Title == "" {
			items[i].Title = "Notification"
		}
		if items[i].Active == nil {
			active := true
			items[i].Active = &active
		}
	}
	return items, nil
}

func (s *InAppNotificationService) MarkRead(ctx context.Context, notificationID, firebaseID string) error {
	firebaseID = strings.TrimSpace(firebaseID)
	if firebaseID == "" {
		return &domain.ValidationError{Message: "user firebase id is required"}
	}
	if err := domain.ValidateNotificationID(notificationID); err != nil {
		return err
	}
	if s.store == nil {
		return domain.ErrStoreNotConfigured
	}
	return s.store.MarkRead(ctx, notificationID, firebaseID)
}

func (s *InAppNotificationService) MarkManyRead(ctx context.Context, firebaseID string, notificationIDs []string) error {
	firebaseID = strings.TrimSpace(firebaseID)
	if firebaseID == "" {
		return &domain.ValidationError{Message: "user firebase id is required"}
	}
	if len(notificationIDs) > domain.MaxMarkReadBatchSize {
		return &domain.ValidationError{Message: fmt.Sprintf("at most %d notification ids may be marked read at once", domain.MaxMarkReadBatchSize)}
	}

	seen := make(map[string]struct{}, len(notificationIDs))
	deduped := make([]string, 0, len(notificationIDs))
	for _, id := range notificationIDs {
		if err := domain.ValidateNotificationID(id); err != nil {
			return err
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}

	if s.store == nil {
		return domain.ErrStoreNotConfigured
	}
	if len(deduped) == 0 {
		return nil
	}

	_, err := s.store.MarkManyRead(ctx, firebaseID, deduped)
	return err
}

func (s *InAppNotificationService) DeleteNotification(ctx context.Context, notificationID, firebaseID string) error {
	firebaseID = strings.TrimSpace(firebaseID)
	if firebaseID == "" {
		return &domain.ValidationError{Message: "user firebase id is required"}
	}
	if err := domain.ValidateNotificationID(notificationID); err != nil {
		return err
	}
	if s.store == nil {
		return domain.ErrStoreNotConfigured
	}
	return s.store.Delete(ctx, notificationID, firebaseID)
}

// SendTemplatedNotification executes a single attempt per delivery (zero double-retry amplification).
// Terminal/idempotent outcomes return nil; retryable Sanity/Firestore errors wrap domain.ErrTransientFailure.
func (s *InAppNotificationService) SendTemplatedNotification(ctx context.Context, evt events.InAppNotificationRequested) error {
	templateKey := strings.TrimSpace(evt.TemplateKey)
	recipientID := strings.TrimSpace(evt.RecipientFirebaseID)
	if templateKey == "" || recipientID == "" {
		slog.Warn("skipping in-app notification with missing templateKey or recipientFirebaseId",
			"template_key", templateKey,
			"has_recipient", recipientID != "",
		)
		return nil
	}
	if s.store == nil || s.templates == nil {
		return fmt.Errorf("%w: in-app notification store or template provider not configured", domain.ErrTransientFailure)
	}

	tmpl, err := s.templates.GetTemplate(ctx, templateKey)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("%w: fetch notification template %q: %v", domain.ErrTransientFailure, templateKey, err)
	}
	if tmpl == nil {
		slog.Warn("notification template not found in CMS; terminal ACK", "template_key", templateKey)
		return nil
	}

	message := domain.RenderTemplate(tmpl.MessageTemplate, evt.Variables)
	notifType := strings.TrimSpace(tmpl.Type)
	if notifType == "" {
		notifType = "system"
	}

	input := domain.CreateInAppInput{
		UserID:              recipientID,
		Type:                notifType,
		Title:               tmpl.Title,
		Message:             message,
		RelatedItemID:       nonEmptyPtr(evt.RelatedItemID),
		RelatedItemType:     nonEmptyPtr(evt.RelatedItemType),
		PrimaryButtonText:   nonEmptyPtr(tmpl.PrimaryButtonText),
		SecondaryButtonText: nonEmptyPtr(tmpl.SecondaryButtonText),
		Active:              true,
		IdempotencyKey:      strings.TrimSpace(evt.IdempotencyKey),
	}

	docID, err := s.store.Create(ctx, input)
	if err != nil {
		if errors.Is(err, domain.ErrAlreadyExists) {
			slog.Info("idempotent in-app notification already exists; skipping",
				"template_key", templateKey,
				"idempotency_key", input.IdempotencyKey,
			)
			return nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, domain.ErrPermanentFailure) {
			return err
		}
		return fmt.Errorf("%w: create in-app notification %q: %v", domain.ErrTransientFailure, templateKey, err)
	}

	slog.Info("in-app notification created",
		"template_key", templateKey,
		"doc_id", docID,
	)
	return nil
}

func nonEmptyPtr(v string) *string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}
