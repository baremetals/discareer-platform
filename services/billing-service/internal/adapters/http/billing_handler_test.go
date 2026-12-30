package httpadapter_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	httpadapter "discareer.co.uk/billing-service/internal/adapters/http"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/testkit"
)

type stubUserClient struct {
	user *domain.UserRef
	err  error
}

func (s stubUserClient) GetUserByFirebaseID(_ context.Context, _ string) (*domain.UserRef, error) {
	return s.user, s.err
}

type stubSubRepo struct {
	sub *domain.Subscription
	err error
}

func (s stubSubRepo) GetActiveByUserID(_ context.Context, _ int64) (*domain.Subscription, error) {
	return s.sub, s.err
}

func TestBillingHandler_ErrorMapping(t *testing.T) {
	// 1. Upstream gRPC failure -> 502 Bad Gateway
	mux := http.NewServeMux()
	svc := application.NewBillingService(
		stubSubRepo{},
		stubUserClient{err: fmt.Errorf("%w: timeout", domain.ErrUpstreamUnavailable)},
	)
	httpadapter.NewBillingHandler(svc, nil).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/subscription/status", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream error, got %d", rec.Code)
	}

	// 2. Local Postgres DB failure -> 500 Internal Server Error
	mux2 := http.NewServeMux()
	svc2 := application.NewBillingService(
		stubSubRepo{err: errors.New("connection reset by postgres")},
		stubUserClient{user: &domain.UserRef{ID: 1, FirebaseID: "fb_1"}},
	)
	httpadapter.NewBillingHandler(svc2, nil).RegisterRoutes(mux2)

	req2 := httptest.NewRequest(http.MethodGet, "/api/subscription/status", nil)
	req2.Header.Set("X-User-Firebase-UID", "fb_1")
	rec2 := httptest.NewRecorder()
	mux2.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on DB error, got %d", rec2.Code)
	}
}

func TestBillingHandler_StatusGoldenContract(t *testing.T) {
	mux := http.NewServeMux()
	svc := application.NewBillingService(
		stubSubRepo{sub: &domain.Subscription{
			ID:        "101",
			UserID:    42,
			Plan:      "pro_annual",
			Provider:  "STRIPE",
			Status:    "ACTIVE",
			ExpiresAt: "2027-01-30T00:00:00Z",
		}},
		stubUserClient{user: &domain.UserRef{
			ID:                 42,
			FirebaseID:         "fb_ada",
			Email:              "ada@discareer.co.uk",
			SubscriptionStatus: "PRO",
		}},
	)
	httpadapter.NewBillingHandler(svc, nil).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/subscription/status", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_ada")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}

	testkit.AssertJSONContract(
		t,
		rec.Body.Bytes(),
		"testdata/subscription_status.golden.json",
		testkit.MaskString("servedByPod"),
		testkit.MaskNumber("latencyMs"),
	)
}
