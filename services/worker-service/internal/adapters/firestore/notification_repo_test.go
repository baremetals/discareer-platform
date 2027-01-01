package firestoreadapter

import (
	"context"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/worker-service/internal/domain"
)

func TestNewNotificationRepo_EmptyConfig(t *testing.T) {
	_, err := NewNotificationRepo(context.Background(), "   ")
	if !errors.Is(err, domain.ErrStoreNotConfigured) {
		t.Fatalf("expected ErrStoreNotConfigured, got %v", err)
	}
}

func TestDocToDomain_ExactFieldMappingAndDefaults(t *testing.T) {
	ts := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	got := docToDomain("doc-123", map[string]any{
		"userId":                "fb-uid-1",
		"type":                  "job_match",
		"message":               "New Go role matched",
		"read":                  false,
		"created_at":            ts,
		"related_item_id":       int64(42),
		"primary_button_text":   "View",
		"secondary_button_text": "Dismiss",
		"logo_url":              "https://cdn.discareer.co.uk/logo.png",
	})

	if got.ID != "doc-123" || got.Title != "Notification" || got.UserID != "fb-uid-1" {
		t.Fatalf("unexpected base fields: %+v", got)
	}
	if got.Type == nil || *got.Type != "job_match" {
		t.Fatalf("unexpected type: %v", got.Type)
	}
	if got.CreatedAt == nil || *got.CreatedAt != ts.Unix() {
		t.Fatalf("unexpected createdAt: %v", got.CreatedAt)
	}
	if got.ItemID != int64(42) {
		t.Fatalf("unexpected itemId: %v", got.ItemID)
	}
	if got.Active == nil || !*got.Active {
		t.Fatalf("expected default active=true, got %v", got.Active)
	}
	if got.PrimaryButtonText == nil || *got.PrimaryButtonText != "View" {
		t.Fatalf("unexpected primaryButtonText: %v", got.PrimaryButtonText)
	}
	if got.SecondaryButtonText == nil || *got.SecondaryButtonText != "Dismiss" {
		t.Fatalf("unexpected secondaryButtonText: %v", got.SecondaryButtonText)
	}
	if got.LogoURL == nil || *got.LogoURL != "https://cdn.discareer.co.uk/logo.png" {
		t.Fatalf("unexpected logoUrl: %v", got.LogoURL)
	}
}

func TestNotificationRepo_PingTTLCache(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	calls := 0
	var nextErr error

	repo := &NotificationRepo{
		nowFn: func() time.Time { return now },
		pingFn: func(context.Context) error {
			calls++
			return nextErr
		},
	}

	// 1. Initial success cached for 5 minutes.
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("expected nil ping, got %v", err)
	}
	now = now.Add(4*time.Minute + 59*time.Second)
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("expected cached nil ping, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 live ping within 5m success TTL, got %d", calls)
	}

	// 2. After 5m TTL expires, probe runs again and caches failure for 30s.
	now = now.Add(2 * time.Second)
	nextErr = domain.ErrStoreUnavailable
	if err := repo.Ping(context.Background()); !errors.Is(err, domain.ErrStoreUnavailable) {
		t.Fatalf("expected ErrStoreUnavailable, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 live pings after 5m expiry, got %d", calls)
	}

	now = now.Add(29 * time.Second)
	if err := repo.Ping(context.Background()); !errors.Is(err, domain.ErrStoreUnavailable) {
		t.Fatalf("expected cached ErrStoreUnavailable within 30s failure TTL, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 live pings within 30s failure TTL, got %d", calls)
	}

	// 3. After 30s failure TTL expires, probe recovers cleanly.
	now = now.Add(2 * time.Second)
	nextErr = nil
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("expected recovered nil ping, got %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 live pings after 30s failure expiry, got %d", calls)
	}
}
