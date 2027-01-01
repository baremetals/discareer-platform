package application_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/adapters/memory"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
)

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }
func boolPtr(b bool) *bool    { return &b }

func TestInAppNotificationService_ListLimitDefaultsAndUnreadFilter(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{ID: "n1", UserID: "uid-1", Title: "", Message: "m1", Read: false, CreatedAt: int64Ptr(200)})
	store.Seed(domain.InAppNotification{ID: "n2", UserID: "uid-1", Title: "Read", Message: "m2", Read: true, CreatedAt: int64Ptr(100)})
	store.Seed(domain.InAppNotification{ID: "n3", UserID: "uid-2", Title: "Other", Message: "m3", Read: false, CreatedAt: int64Ptr(300)})

	svc := application.NewInAppNotificationService(store, memory.NewTemplateProvider())

	// Out-of-range limits (<1 or >100) must default to 50.
	for _, badLimit := range []int{-5, 0, 101, 500} {
		items, err := svc.ListNotifications(context.Background(), "uid-1", badLimit, false)
		if err != nil {
			t.Fatalf("limit %d: unexpected err: %v", badLimit, err)
		}
		if store.LastLimit != 50 {
			t.Fatalf("limit %d: expected store limit 50, got %d", badLimit, store.LastLimit)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items for uid-1, got %d", len(items))
		}
		if items[0].Title != "Notification" {
			t.Fatalf("expected default title 'Notification', got %q", items[0].Title)
		}
		if items[0].Active == nil || !*items[0].Active {
			t.Fatalf("expected default active=true, got %v", items[0].Active)
		}
	}

	unread, err := svc.ListNotifications(context.Background(), "uid-1", 25, true)
	if err != nil {
		t.Fatalf("unread list failed: %v", err)
	}
	if store.LastLimit != 25 || !store.LastUnreadOnly {
		t.Fatalf("expected limit=25 unreadOnly=true, got limit=%d unreadOnly=%v", store.LastLimit, store.LastUnreadOnly)
	}
	if len(unread) != 1 || unread[0].ID != "n1" {
		t.Fatalf("expected only unread n1, got %+v", unread)
	}
}

func TestInAppNotificationService_MarkReadAndDeleteOwnership(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{ID: "n1", UserID: "uid-1", Title: "T", Message: "M", Read: false, Active: boolPtr(true)})
	svc := application.NewInAppNotificationService(store, nil)

	// IDOR check -> ErrForbidden
	if err := svc.MarkRead(context.Background(), "n1", "uid-2"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	// Missing -> ErrNotificationNotFound
	if err := svc.MarkRead(context.Background(), "missing", "uid-1"); !errors.Is(err, domain.ErrNotificationNotFound) {
		t.Fatalf("expected ErrNotificationNotFound, got %v", err)
	}
	// Path traversal -> ErrInvalidInput
	if err := svc.MarkRead(context.Background(), "../bad", "uid-1"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
	// Happy mark read
	if err := svc.MarkRead(context.Background(), "n1", "uid-1"); err != nil {
		t.Fatalf("mark read failed: %v", err)
	}
	got, _ := store.Get("n1")
	if !got.Read {
		t.Fatal("expected n1.Read to be true")
	}

	// Delete IDOR -> ErrForbidden
	if err := svc.DeleteNotification(context.Background(), "n1", "uid-2"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on delete, got %v", err)
	}
	// Happy delete
	if err := svc.DeleteNotification(context.Background(), "n1", "uid-1"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if store.Count() != 0 {
		t.Fatalf("expected 0 docs after delete, got %d", store.Count())
	}
}

func TestInAppNotificationService_MarkManyReadDedupeEmptyAndCap(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{ID: "n1", UserID: "uid-1", Read: false})
	store.Seed(domain.InAppNotification{ID: "n2", UserID: "uid-2", Read: false})
	svc := application.NewInAppNotificationService(store, nil)

	// Empty ids short-circuits with 0 store calls.
	if err := svc.MarkManyRead(context.Background(), "uid-1", []string{}); err != nil {
		t.Fatalf("empty MarkManyRead failed: %v", err)
	}
	if store.MarkManyReadCalls() != 0 {
		t.Fatalf("expected 0 store calls for empty ids, got %d", store.MarkManyReadCalls())
	}

	// Deduplicates ids and skips non-owned / missing cleanly.
	if err := svc.MarkManyRead(context.Background(), "uid-1", []string{"n1", "n1", "n2", "missing"}); err != nil {
		t.Fatalf("MarkManyRead failed: %v", err)
	}
	if store.MarkManyReadCalls() != 1 {
		t.Fatalf("expected 1 store call, got %d", store.MarkManyReadCalls())
	}
	if len(store.LastMarkManyIDs) != 3 {
		t.Fatalf("expected 3 deduplicated ids, got %v", store.LastMarkManyIDs)
	}
	n1, _ := store.Get("n1")
	n2, _ := store.Get("n2")
	if !n1.Read || n2.Read {
		t.Fatalf("expected n1 read=true, n2 read=false; got n1=%v n2=%v", n1.Read, n2.Read)
	}

	// >100 IDs rejected.
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("id-%d", i)
	}
	if err := svc.MarkManyRead(context.Background(), "uid-1", tooMany); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for >100 ids, got %v", err)
	}
}

func TestInAppNotificationService_SendTemplatedNotification(t *testing.T) {
	store := memory.NewNotificationStore()
	templates := memory.NewTemplateProvider()
	templates.Set("welcome_user", &domain.NotificationTemplate{
		Key:                 "welcome_user",
		Type:                "system",
		Title:               "Welcome to discareer",
		MessageTemplate:     "Hello {first_name}, welcome aboard!",
		PrimaryButtonText:   "Explore",
		SecondaryButtonText: "Later",
	})

	svc := application.NewInAppNotificationService(store, templates)

	// Happy path + idempotent replay (AlreadyExists -> terminal nil).
	evt := events.InAppNotificationRequested{
		TemplateKey:         "welcome_user",
		RecipientFirebaseID: "uid-1",
		Variables:           map[string]string{"first_name": "Daniel"},
		RelatedItemID:       "item-9",
		RelatedItemType:     "onboarding",
		IdempotencyKey:      "welcome-uid-1",
	}
	if err := svc.SendTemplatedNotification(context.Background(), evt); err != nil {
		t.Fatalf("SendTemplatedNotification failed: %v", err)
	}
	doc, ok := store.Get("welcome-uid-1")
	if !ok {
		t.Fatal("expected deterministic doc id welcome-uid-1")
	}
	if doc.Message != "Hello Daniel, welcome aboard!" || doc.PrimaryButtonText == nil || *doc.PrimaryButtonText != "Explore" {
		t.Fatalf("unexpected created doc: %+v", doc)
	}

	// Replay same idempotency key -> terminal nil, still 1 doc.
	if err := svc.SendTemplatedNotification(context.Background(), evt); err != nil {
		t.Fatalf("expected nil on idempotent replay, got %v", err)
	}
	if store.Count() != 1 {
		t.Fatalf("expected 1 doc after replay, got %d", store.Count())
	}

	// Missing template -> terminal nil.
	if err := svc.SendTemplatedNotification(context.Background(), events.InAppNotificationRequested{
		TemplateKey:         "unknown_key",
		RecipientFirebaseID: "uid-1",
	}); err != nil {
		t.Fatalf("expected nil for missing template, got %v", err)
	}

	// Transient CMS error -> ErrTransientFailure (single attempt, no internal retries).
	templates.Err = errors.New("sanity 503")
	templates.Calls = 0
	err := svc.SendTemplatedNotification(context.Background(), evt)
	if !errors.Is(err, domain.ErrTransientFailure) {
		t.Fatalf("expected ErrTransientFailure on CMS outage, got %v", err)
	}
	if templates.Calls != 1 {
		t.Fatalf("expected exactly 1 attempt (zero double-retry amplification), got %d", templates.Calls)
	}
	templates.Err = nil

	// Transient Firestore error -> ErrTransientFailure (single attempt).
	store.CreateErr = errors.New("firestore unavailable")
	before := store.CreateCalls()
	err = svc.SendTemplatedNotification(context.Background(), evt)
	if !errors.Is(err, domain.ErrTransientFailure) {
		t.Fatalf("expected ErrTransientFailure on Firestore outage, got %v", err)
	}
	if store.CreateCalls()-before != 1 {
		t.Fatalf("expected exactly 1 store attempt, got %d", store.CreateCalls()-before)
	}
}

func TestInAppNotificationService_UnconfiguredStore(t *testing.T) {
	svc := application.NewInAppNotificationService(nil, nil)
	if _, err := svc.ListNotifications(context.Background(), "uid-1", 50, false); !errors.Is(err, domain.ErrStoreNotConfigured) {
		t.Fatalf("expected ErrStoreNotConfigured, got %v", err)
	}
	if err := svc.MarkRead(context.Background(), "n1", "uid-1"); !errors.Is(err, domain.ErrStoreNotConfigured) {
		t.Fatalf("expected ErrStoreNotConfigured, got %v", err)
	}
	if err := svc.MarkManyRead(context.Background(), "uid-1", []string{"n1"}); !errors.Is(err, domain.ErrStoreNotConfigured) {
		t.Fatalf("expected ErrStoreNotConfigured, got %v", err)
	}
	if err := svc.DeleteNotification(context.Background(), "n1", "uid-1"); !errors.Is(err, domain.ErrStoreNotConfigured) {
		t.Fatalf("expected ErrStoreNotConfigured, got %v", err)
	}
}
