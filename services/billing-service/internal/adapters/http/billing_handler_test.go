package httpadapter_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpadapter "discareer.co.uk/billing-service/internal/adapters/http"
	"discareer.co.uk/billing-service/internal/adapters/memory"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/testkit"
)

func setupHandlerTest() (*http.ServeMux, *memory.SubscriptionRepo, *memory.UserClientFake, *memory.StripeGatewayFake) {
	subs := memory.NewSubscriptionRepo()
	users := memory.NewUserClientFake()
	stripeFake := memory.NewStripeGatewayFake()

	purchased := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	expires := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	users.Seed(domain.UserRef{
		ID:                 1,
		FirebaseID:         "fb_uid_1",
		Email:              "daniel@discareer.co.uk",
		FirstName:          "Daniel",
		LastName:           "Asante",
		StripeCustomerID:   "cus_1",
		SubscriptionStatus: domain.StatusPro,
	})
	subs.Seed(domain.Subscription{
		UserID:               1,
		OriginalTxID:         "tx_1",
		ProductID:            "pro_annual",
		Provider:             domain.ProviderStripe,
		PurchasedAt:          purchased,
		ExpiresAt:            &expires,
		IsTrialPeriod:        false,
		LastWebhookEventType: "INITIAL_PURCHASE",
	})
	stripeFake.Invoices = []domain.InvoiceItem{
		{
			ID:            "in_test_1",
			Plan:          "pro",
			Description:   "Yearly Invoice",
			Date:          "January 05, 2026",
			Amount:        "£99.99",
			Status:        "Paid",
			PDFURL:        "https://invoice.stripe.com/i/in_test_1",
			InvoiceNumber: "INV-0001",
			Subtotal:      "£99.99",
			Tax:           "£16.66",
			Total:         "£99.99",
			PaymentMethod: "pm_card_visa",
		},
	}

	svc := application.NewBillingService(subs, users, stripeFake, nil, "https://discareer.co.uk")
	mux := http.NewServeMux()
	httpadapter.NewHealthHandler("billing-service", httpadapter.DependencyCheck{Name: "postgres", Ping: func(context.Context) error { return nil }}).RegisterRoutes(mux)
	httpadapter.NewBillingHandler(svc).RegisterRoutes(mux)
	return mux, subs, users, stripeFake
}

func TestBillingHandler_GoldenContracts(t *testing.T) {
	mux, _, _, _ := setupHandlerTest()

	cases := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		golden     string
	}{
		{"subscription_status", http.MethodGet, "/api/subscription/subscription-status", "", http.StatusOK, "testdata/subscription_status.golden.json"},
		{"subscription_history", http.MethodGet, "/api/subscription/subscription-history", "", http.StatusOK, "testdata/subscription_history.golden.json"},
		{"check_access", http.MethodGet, "/api/subscription/check-access/cv_generation", "", http.StatusOK, "testdata/check_access.golden.json"},
		{"checkout_session", http.MethodPost, "/api/subscription/create-checkout-session", `{"priceId":"price_123"}`, http.StatusCreated, "testdata/checkout_session.golden.json"},
		{"portal_session", http.MethodPost, "/api/subscription/create-portal-session", "", http.StatusOK, "testdata/portal_session.golden.json"},
		{"invoices", http.MethodGet, "/api/subscription/invoices", "", http.StatusOK, "testdata/invoices.golden.json"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			testkit.AssertJSONContract(t, rec.Body.Bytes(), tc.golden)
		})
	}
}

func TestBillingHandler_SecurityAndErrorMapping(t *testing.T) {
	mux, subs, users, stripeFake := setupHandlerTest()

	// 401 when X-User-Firebase-UID missing
	req := httptest.NewRequest(http.MethodGet, "/api/subscription/subscription-status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// 404 unknown feature
	req = httptest.NewRequest(http.MethodGet, "/api/subscription/check-access/nonexistent", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 unknown feature, got %d", rec.Code)
	}

	// 422 missing priceId
	req = httptest.NewRequest(http.MethodPost, "/api/subscription/create-checkout-session", strings.NewReader(`{"priceId":"   "}`))
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 missing priceId, got %d", rec.Code)
	}

	// 400 safe error on Stripe bad request (never leaks raw SDK string)
	stripeFake.PortalErr = domain.ErrStripeBadRequest
	req = httptest.NewRequest(http.MethodPost, "/api/subscription/create-portal-session", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 StripeBadRequest, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk_") {
		t.Fatalf("response leaked secret material: %s", rec.Body.String())
	}
	stripeFake.PortalErr = nil

	// 502 when upstream core-api unavailable
	users.GetErr = domain.ErrUpstreamUnavailable
	req = httptest.NewRequest(http.MethodGet, "/api/subscription/subscription-status", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 upstream unavailable, got %d", rec.Code)
	}
	users.GetErr = nil

	// 500 when Postgres fails
	subs.SetFailErr(errors.New("db connection dropped"))
	req = httptest.NewRequest(http.MethodGet, "/api/subscription/subscription-status", nil)
	req.Header.Set("X-User-Firebase-UID", "fb_uid_1")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 DB error, got %d", rec.Code)
	}
}

func TestHealthHandler_OptionalDegradedAndHardFailure(t *testing.T) {
	mux := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"billing-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: func(context.Context) error { return nil }},
		httpadapter.DependencyCheck{Name: "consumer", Ping: func(context.Context) error { return errors.New("reconnecting") }, Optional: true},
	).RegisterRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"degraded"`) {
		t.Fatalf("expected 200 degraded for optional check, got %d %s", rec.Code, rec.Body.String())
	}

	muxFail := http.NewServeMux()
	httpadapter.NewHealthHandler(
		"billing-service",
		httpadapter.DependencyCheck{Name: "postgres", Ping: func(context.Context) error { return errors.New("pg down") }},
	).RegisterRoutes(muxFail)
	rec = httptest.NewRecorder()
	muxFail.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for hard check failure, got %d", rec.Code)
	}
}
