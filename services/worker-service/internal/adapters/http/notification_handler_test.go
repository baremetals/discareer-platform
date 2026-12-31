package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"discareer.co.uk/testkit"
	httpadapter "discareer.co.uk/worker-service/internal/adapters/http"
	"discareer.co.uk/worker-service/internal/adapters/memory"
	"discareer.co.uk/worker-service/internal/application"
	"discareer.co.uk/worker-service/internal/domain"
)

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }
func boolPtr(b bool) *bool    { return &b }

func newTestNotificationMux(store *memory.NotificationStore) *http.ServeMux {
	var svc *application.InAppNotificationService
	if store == nil {
		svc = application.NewInAppNotificationService(nil, nil)
	} else {
		svc = application.NewInAppNotificationService(store, memory.NewTemplateProvider())
	}
	mux := http.NewServeMux()
	httpadapter.NewNotificationHandler(svc).RegisterRoutes(mux)
	return mux
}

func TestNotificationHandler_ListGoldenContractAndFilters(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{
		ID:                "notif-1",
		Title:             "New Job Match",
		UserID:            "fb-uid-1",
		Type:              strPtr("job_match"),
		Message:           "Your profile matched a Go Backend role.",
		Read:              false,
		CreatedAt:         int64Ptr(1735689600),
		ItemID:            "job-42",
		PrimaryButtonText: strPtr("View Role"),
		LogoURL:           strPtr("https://cdn.discareer.co.uk/logo.png"),
		Active:            boolPtr(true),
	})
	mux := newTestNotificationMux(store)

	req := httptest.NewRequest(http.MethodGet, "/api/notifications?unread_only=true&limit=20", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/notifications_list.golden.json")
}

func TestNotificationHandler_AuthAndErrorMapping(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{ID: "n1", UserID: "fb-uid-owner", Message: "hi"})
	mux := newTestNotificationMux(store)

	// 401 missing X-User-Firebase-UID across all 4 endpoints
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/notifications", ""},
		{http.MethodPatch, "/api/notifications/n1/read", ""},
		{http.MethodPatch, "/api/notifications/mark-all-read", `{"ids":["n1"]}`},
		{http.MethodDelete, "/api/notifications/n1", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without UID: got %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// 400 invalid limit
	req := httptest.NewRequest(http.MethodGet, "/api/notifications?limit=notanint", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-owner")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit: got %d, want 400", rec.Code)
	}

	// 400 path traversal (URL-encoded ..)
	req = httptest.NewRequest(http.MethodPatch, "/api/notifications/bad..id/read", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-owner")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal id: got %d, want 400", rec.Code)
	}

	// 403 IDOR on PATCH read & DELETE
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		path := "/api/notifications/n1"
		if method == http.MethodPatch {
			path += "/read"
		}
		req = httptest.NewRequest(method, path, nil)
		req.Header.Set("X-User-Firebase-UID", "fb-uid-attacker")
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s IDOR: got %d, want 403", method, rec.Code)
		}
	}

	// 404 missing notification
	req = httptest.NewRequest(http.MethodDelete, "/api/notifications/missing-id", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-owner")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing delete: got %d, want 404", rec.Code)
	}

	// 502 Firestore upstream error (must NOT leak internal SDK error string)
	store.ListErr = fmt.Errorf("%w: rpc error: code = Unavailable desc = internal secret host", domain.ErrStoreUnavailable)
	req = httptest.NewRequest(http.MethodGet, "/api/notifications", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-owner")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("store error: got %d, want 502", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "internal secret host") {
		t.Fatalf("raw firestore error leaked to client: %s", rec.Body.String())
	}
	store.ListErr = nil

	// 503 when Firestore is unconfigured
	unconfiguredMux := newTestNotificationMux(nil)
	req = httptest.NewRequest(http.MethodGet, "/api/notifications", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-owner")
	rec = httptest.NewRecorder()
	unconfiguredMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured store: got %d, want 503", rec.Code)
	}
}

func TestNotificationHandler_MarkAllReadAndCRUDHappyPaths(t *testing.T) {
	store := memory.NewNotificationStore()
	store.Seed(domain.InAppNotification{ID: "n1", UserID: "fb-uid-1", Read: false})
	store.Seed(domain.InAppNotification{ID: "n2", UserID: "fb-uid-1", Read: false})
	mux := newTestNotificationMux(store)

	// Empty ids: [] -> 204 with 0 store calls
	req := httptest.NewRequest(http.MethodPatch, "/api/notifications/mark-all-read", strings.NewReader(`{"ids":[]}`))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("empty mark-all-read: got %d, want 204", rec.Code)
	}
	if store.MarkManyReadCalls() != 0 {
		t.Fatalf("expected 0 store calls for empty ids, got %d", store.MarkManyReadCalls())
	}

	// Body > 16 KiB -> 413
	hugeBody := []byte(`{"ids":["` + strings.Repeat("a", 17*1024) + `"]}`)
	req = httptest.NewRequest(http.MethodPatch, "/api/notifications/mark-all-read", bytes.NewReader(hugeBody))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: got %d, want 413", rec.Code)
	}

	// Happy mark-all-read
	req = httptest.NewRequest(http.MethodPatch, "/api/notifications/mark-all-read", strings.NewReader(`{"ids":["n1","n1"]}`))
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("mark-all-read: got %d, want 204", rec.Code)
	}
	n1, _ := store.Get("n1")
	if !n1.Read {
		t.Fatal("expected n1 marked read")
	}

	// Happy single mark read
	req = httptest.NewRequest(http.MethodPatch, "/api/notifications/n2/read", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("mark-read: got %d, want 204", rec.Code)
	}

	// Happy delete
	req = httptest.NewRequest(http.MethodDelete, "/api/notifications/n2", nil)
	req.Header.Set("X-User-Firebase-UID", "fb-uid-1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d, want 204", rec.Code)
	}
	if _, exists := store.Get("n2"); exists {
		t.Fatal("expected n2 deleted")
	}
}

func TestHealthHandler_OptionalDegradedAndReady(t *testing.T) {
	// Both event_bus and firestore optional -> degraded still returns 200 OK
	h := httpadapter.NewHealthHandler("worker-service",
		httpadapter.DependencyCheck{Name: "event_bus", Ping: func(context.Context) error { return errors.New("rmq restarting") }, Optional: true},
		httpadapter.DependencyCheck{Name: "firestore", Ping: func(context.Context) error { return errors.New("unconfigured") }, Optional: true},
	)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/livez got %d, want 200", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("degraded optional /readyz got %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal /readyz: %v", err)
	}
	if body["status"] != "degraded" {
		t.Fatalf("expected status=degraded, got %+v", body)
	}

	// All healthy -> ready 200 OK
	hReady := httpadapter.NewHealthHandler("worker-service",
		httpadapter.DependencyCheck{Name: "event_bus", Ping: func(context.Context) error { return nil }, Optional: true},
		httpadapter.DependencyCheck{Name: "firestore", Ping: func(context.Context) error { return nil }, Optional: true},
	)
	muxReady := http.NewServeMux()
	hReady.RegisterRoutes(muxReady)
	rec = httptest.NewRecorder()
	muxReady.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ready"`) {
		t.Fatalf("healthy /readyz got %d %s", rec.Code, rec.Body.String())
	}
}
