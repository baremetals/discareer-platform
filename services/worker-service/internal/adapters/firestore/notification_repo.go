package firestoreadapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/firestore"
	firebase "firebase.google.com/go/v4"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/worker-service/internal/domain"
)

const (
	notificationsCollection = "notifications"
	pingSuccessTTL          = 5 * time.Minute
	pingFailureTTL          = 30 * time.Second
)

type NotificationRepo struct {
	client *firestore.Client

	pingMu        sync.Mutex
	pingCheckedAt time.Time
	pingLastErr   error
	pingFn        func(ctx context.Context) error
	nowFn         func() time.Time
}

func NewNotificationRepo(ctx context.Context, adminKeyJSON string) (*NotificationRepo, error) {
	trimmed := strings.TrimSpace(adminKeyJSON)
	if trimmed == "" {
		return nil, domain.ErrStoreNotConfigured
	}
	app, err := firebase.NewApp(ctx, nil, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(trimmed)))
	if err != nil {
		return nil, fmt.Errorf("init firebase app for firestore: %w", err)
	}
	client, err := app.Firestore(ctx)
	if err != nil {
		return nil, fmt.Errorf("init firestore client: %w", err)
	}
	repo := &NotificationRepo{
		client: client,
		nowFn:  time.Now,
	}
	repo.pingFn = repo.livePing
	return repo, nil
}

func (r *NotificationRepo) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}

// Ping checks Firestore reachability with an internal TTL cache (5m on success, 30s on failure)
// so frequent K8s /readyz probes do not burn Firebase Spark free-tier read quota.
func (r *NotificationRepo) Ping(ctx context.Context) error {
	if r == nil || (r.client == nil && r.pingFn == nil) {
		return domain.ErrStoreNotConfigured
	}

	nowFn := r.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	r.pingMu.Lock()
	if !r.pingCheckedAt.IsZero() {
		ttl := pingSuccessTTL
		if r.pingLastErr != nil {
			ttl = pingFailureTTL
		}
		if now.Sub(r.pingCheckedAt) < ttl {
			cachedErr := r.pingLastErr
			r.pingMu.Unlock()
			return cachedErr
		}
	}
	pingFn := r.pingFn
	if pingFn == nil {
		pingFn = r.livePing
	}
	r.pingMu.Unlock()

	err := pingFn(ctx)

	r.pingMu.Lock()
	r.pingCheckedAt = nowFn()
	r.pingLastErr = err
	r.pingMu.Unlock()
	return err
}

func (r *NotificationRepo) livePing(ctx context.Context) error {
	iter := r.client.Collection(notificationsCollection).Limit(1).Documents(ctx)
	defer iter.Stop()
	_, err := iter.Next()
	if err != nil && err != iterator.Done {
		return fmt.Errorf("%w: firestore ping failed: %v", domain.ErrStoreUnavailable, err)
	}
	return nil
}

func (r *NotificationRepo) ListByFirebaseID(ctx context.Context, firebaseID string, limit int, unreadOnly bool) ([]domain.InAppNotification, error) {
	q := r.client.Collection(notificationsCollection).Where("userId", "==", firebaseID)
	if unreadOnly {
		q = q.Where("read", "==", false)
	}
	q = q.OrderBy("created_at", firestore.Desc).Limit(limit)

	iter := q.Documents(ctx)
	defer iter.Stop()

	results := make([]domain.InAppNotification, 0)
	for {
		doc, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: list notifications: %v", domain.ErrStoreUnavailable, err)
		}
		results = append(results, docToDomain(doc.Ref.ID, doc.Data()))
	}
	return results, nil
}

func (r *NotificationRepo) MarkRead(ctx context.Context, notificationID, firebaseID string) error {
	ref := r.client.Collection(notificationsCollection).Doc(notificationID)
	snap, err := ref.Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return domain.ErrNotificationNotFound
		}
		return fmt.Errorf("%w: get notification: %v", domain.ErrStoreUnavailable, err)
	}

	if stringField(snap.Data(), "userId") != firebaseID {
		slog.Warn("unauthorized notification update attempt", "notification_id", notificationID)
		return domain.ErrForbidden
	}

	if _, err := ref.Update(ctx, []firestore.Update{{Path: "read", Value: true}}); err != nil {
		if status.Code(err) == codes.NotFound {
			return domain.ErrNotificationNotFound
		}
		return fmt.Errorf("%w: update notification read status: %v", domain.ErrStoreUnavailable, err)
	}
	return nil
}

func (r *NotificationRepo) MarkManyRead(ctx context.Context, firebaseID string, notificationIDs []string) (int, error) {
	if len(notificationIDs) == 0 {
		return 0, nil
	}

	col := r.client.Collection(notificationsCollection)
	refs := make([]*firestore.DocumentRef, 0, len(notificationIDs))
	for _, id := range notificationIDs {
		refs = append(refs, col.Doc(id))
	}

	snaps, err := r.client.GetAll(ctx, refs)
	if err != nil {
		return 0, fmt.Errorf("%w: batch fetch notifications: %v", domain.ErrStoreUnavailable, err)
	}

	bw := r.client.BulkWriter(ctx)
	jobs := make([]*firestore.BulkWriterJob, 0, len(snaps))
	for _, snap := range snaps {
		if snap == nil || !snap.Exists() {
			continue
		}
		data := snap.Data()
		if stringField(data, "userId") != firebaseID {
			slog.Warn("unauthorized bulk notification update skipped", "notification_id", snap.Ref.ID)
			continue
		}
		if boolField(data, "read", false) {
			continue
		}
		job, err := bw.Update(snap.Ref, []firestore.Update{{Path: "read", Value: true}})
		if err != nil {
			bw.End()
			return 0, fmt.Errorf("%w: queue bulk notification update: %v", domain.ErrStoreUnavailable, err)
		}
		jobs = append(jobs, job)
	}
	bw.End()

	if len(jobs) == 0 {
		return 0, nil
	}

	updated := 0
	for _, job := range jobs {
		if _, err := job.Results(); err != nil {
			if status.Code(err) == codes.NotFound {
				continue
			}
			return updated, fmt.Errorf("%w: commit bulk notification update: %v", domain.ErrStoreUnavailable, err)
		}
		updated++
	}
	return updated, nil
}

func (r *NotificationRepo) Delete(ctx context.Context, notificationID, firebaseID string) error {
	ref := r.client.Collection(notificationsCollection).Doc(notificationID)
	snap, err := ref.Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return domain.ErrNotificationNotFound
		}
		return fmt.Errorf("%w: get notification for delete: %v", domain.ErrStoreUnavailable, err)
	}

	if stringField(snap.Data(), "userId") != firebaseID {
		slog.Warn("unauthorized notification delete attempt", "notification_id", notificationID)
		return domain.ErrForbidden
	}

	if _, err := ref.Delete(ctx); err != nil {
		return fmt.Errorf("%w: delete notification: %v", domain.ErrStoreUnavailable, err)
	}
	return nil
}

func (r *NotificationRepo) Create(ctx context.Context, input domain.CreateInAppInput) (string, error) {
	col := r.client.Collection(notificationsCollection)
	docID := domain.SanitizeIdempotencyDocID(input.IdempotencyKey)
	var ref *firestore.DocumentRef
	if docID != "" {
		ref = col.Doc(docID)
	} else {
		ref = col.NewDoc()
	}

	notifType := strings.TrimSpace(input.Type)
	if notifType == "" {
		notifType = "system"
	}

	payload := map[string]any{
		"id":         ref.ID,
		"userId":     input.UserID,
		"type":       notifType,
		"title":      input.Title,
		"message":    input.Message,
		"read":       false,
		"active":     input.Active,
		"created_at": firestore.ServerTimestamp,
	}
	if input.RelatedItemID != nil {
		payload["related_item_id"] = *input.RelatedItemID
	}
	if input.RelatedItemType != nil {
		payload["related_item_type"] = *input.RelatedItemType
	}
	if input.PrimaryButtonText != nil {
		payload["primary_button_text"] = *input.PrimaryButtonText
	}
	if input.SecondaryButtonText != nil {
		payload["secondary_button_text"] = *input.SecondaryButtonText
	}
	if input.LogoURL != nil {
		payload["logo_url"] = *input.LogoURL
	}

	if docID != "" {
		if _, err := ref.Create(ctx, payload); err != nil {
			if status.Code(err) == codes.AlreadyExists {
				return "", domain.ErrAlreadyExists
			}
			return "", fmt.Errorf("%w: create idempotent notification: %v", domain.ErrStoreUnavailable, err)
		}
		return ref.ID, nil
	}

	if _, err := ref.Set(ctx, payload); err != nil {
		return "", fmt.Errorf("%w: create notification: %v", domain.ErrStoreUnavailable, err)
	}
	return ref.ID, nil
}

func docToDomain(docID string, data map[string]any) domain.InAppNotification {
	id := stringField(data, "id")
	if id == "" {
		id = docID
	}
	title := stringField(data, "title")
	if title == "" {
		title = "Notification"
	}
	active := boolField(data, "active", true)
	return domain.InAppNotification{
		ID:                  id,
		Title:               title,
		UserID:              stringField(data, "userId"),
		Type:                optionalStringField(data, "type"),
		Message:             stringField(data, "message"),
		Read:                boolField(data, "read", false),
		CreatedAt:           unixTimestampField(data, "created_at"),
		ItemID:              data["related_item_id"],
		PrimaryButtonText:   optionalStringField(data, "primary_button_text"),
		SecondaryButtonText: optionalStringField(data, "secondary_button_text"),
		LogoURL:             optionalStringField(data, "logo_url"),
		Active:              &active,
	}
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func optionalStringField(m map[string]any, key string) *string {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

func boolField(m map[string]any, key string, fallback bool) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	b, ok := v.(bool)
	if !ok {
		return fallback
	}
	return b
}

func unixTimestampField(m map[string]any, key string) *int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case time.Time:
		ts := t.Unix()
		return &ts
	case int64:
		ts := t
		return &ts
	case int:
		ts := int64(t)
		return &ts
	case float64:
		ts := int64(t)
		return &ts
	default:
		return nil
	}
}
