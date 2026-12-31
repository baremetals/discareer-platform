package stripeadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	stripeadapter "discareer.co.uk/billing-service/internal/adapters/stripe"
	"discareer.co.uk/billing-service/internal/domain"
)

func TestStripeClient_CheckoutPortalInvoicesAndCancel(t *testing.T) {
	var (
		mu                  sync.Mutex
		checkoutForm        map[string]string
		cancelledSubIDs     []string
		createCustomerCalls int
		portalStatus        = http.StatusOK
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = r.ParseForm()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/customers/cus_deleted":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "cus_deleted", "object": "customer", "deleted": true})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/customers/cus_missing":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"type": "invalid_request_error", "code": "resource_missing", "message": "No such customer"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/customers/cus_outage":
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"type": "api_error", "message": "temporary stripe outage"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/customers":
			mu.Lock()
			createCustomerCalls++
			mu.Unlock()
			if got := r.FormValue("metadata[user_id]"); got != "fb_u1" {
				t.Errorf("customer metadata[user_id] = %q, want fb_u1", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "cus_recreated_1", "object": "customer"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/checkout/sessions":
			mu.Lock()
			checkoutForm = map[string]string{
				"customer":                r.FormValue("customer"),
				"mode":                    r.FormValue("mode"),
				"client_reference_id":     r.FormValue("client_reference_id"),
				"metadata[user_id]":       r.FormValue("metadata[user_id]"),
				"payment_method_types[0]": r.FormValue("payment_method_types[0]"),
				"line_items[0][price]":    r.FormValue("line_items[0][price]"),
				"success_url":             r.FormValue("success_url"),
				"cancel_url":              r.FormValue("cancel_url"),
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "cs_test_123",
				"object": "checkout.session",
				"url":    "https://checkout.stripe.com/c/pay/cs_test_123",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/billing_portal/sessions":
			mu.Lock()
			st := portalStatus
			mu.Unlock()
			if st == http.StatusBadRequest {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"type": "invalid_request_error", "message": "No such customer"},
				})
				return
			}
			if st == http.StatusInternalServerError {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"type": "api_error", "message": "stripe down"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "bps_123",
				"object": "billing_portal.session",
				"url":    "https://billing.stripe.com/p/session/bps_123",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/invoices":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object":   "list",
				"has_more": false,
				"data": []map[string]any{
					{
						"id":                     "in_1",
						"object":                 "invoice",
						"created":                1767571200, // 2026-01-05T00:00:00Z
						"currency":               "gbp",
						"amount_paid":            9999,
						"subtotal":               9999,
						"subtotal_excluding_tax": 8333,
						"total":                  9999,
						"status":                 "paid",
						"hosted_invoice_url":     "https://invoice.stripe.com/i/in_1",
						"number":                 "INV-0001",
						"default_payment_method": "pm_card_visa",
						"lines": map[string]any{
							"object": "list",
							"data": []map[string]any{
								{
									"id": "il_1",
									"pricing": map[string]any{
										"price_details": map[string]any{
											"price":   "price_yr",
											"product": "prod_annual_1",
										},
									},
								},
							},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/subscriptions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object":   "list",
				"has_more": false,
				"data": []map[string]any{
					{"id": "sub_active", "object": "subscription", "status": "active"},
					{"id": "sub_trial", "object": "subscription", "status": "trialing"},
					{"id": "sub_done", "object": "subscription", "status": "canceled"},
				},
			})
		case r.Method == http.MethodDelete && (r.URL.Path == "/v1/subscriptions/sub_active" || r.URL.Path == "/v1/subscriptions/sub_trial"):
			mu.Lock()
			cancelledSubIDs = append(cancelledSubIDs, r.URL.Path)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "sub_cancelled", "object": "subscription", "status": "canceled"})
		default:
			t.Errorf("unexpected stripe call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := stripeadapter.NewClient(stripeadapter.Config{
		SecretKey:        "sk_test_fake",
		MonthlyProductID: "prod_monthly_1",
		AnnualProductID:  "prod_annual_1",
		APIBaseURL:       srv.URL,
		HTTPClient:       srv.Client(),
	})

	ctx := context.Background()

	// 1. Deleted customer gets recreated cleanly
	custID, created, err := client.GetOrCreateCustomer(ctx, &domain.UserRef{
		FirebaseID:       "fb_u1",
		Email:            "u1@discareer.co.uk",
		FirstName:        "Daniel",
		LastName:         "Asante",
		StripeCustomerID: "cus_deleted",
	})
	if err != nil || !created || custID != "cus_recreated_1" {
		t.Fatalf("GetOrCreateCustomer got (%q, %v, %v), want (cus_recreated_1, true, nil)", custID, created, err)
	}

	// 2. Checkout session verifies exact form payload
	checkoutURL, err := client.CreateCheckoutSession(ctx, custID, "fb_u1", "price_yr", "https://discareer.co.uk/dashboard/subscriptions?payment=success", "https://discareer.co.uk/dashboard/subscriptions?payment=cancelled")
	if err != nil || checkoutURL != "https://checkout.stripe.com/c/pay/cs_test_123" {
		t.Fatalf("CreateCheckoutSession: %q, %v", checkoutURL, err)
	}
	mu.Lock()
	if checkoutForm["client_reference_id"] != "fb_u1" || checkoutForm["mode"] != "subscription" || checkoutForm["payment_method_types[0]"] != "card" || checkoutForm["line_items[0][price]"] != "price_yr" {
		t.Fatalf("unexpected checkout form params: %+v", checkoutForm)
	}
	mu.Unlock()

	// 3. Portal session happy path + 400 + 500 error classification
	portalURL, err := client.CreatePortalSession(ctx, custID, "https://discareer.co.uk/dashboard/settings?tab=plans")
	if err != nil || portalURL != "https://billing.stripe.com/p/session/bps_123" {
		t.Fatalf("CreatePortalSession: %q, %v", portalURL, err)
	}
	mu.Lock()
	portalStatus = http.StatusBadRequest
	mu.Unlock()
	if _, err := client.CreatePortalSession(ctx, custID, "https://discareer.co.uk/dashboard/settings?tab=plans"); !errors.Is(err, domain.ErrStripeBadRequest) {
		t.Fatalf("expected ErrStripeBadRequest on 400, got %v", err)
	}
	mu.Lock()
	portalStatus = http.StatusInternalServerError
	mu.Unlock()
	if _, err := client.CreatePortalSession(ctx, custID, "https://discareer.co.uk/dashboard/settings?tab=plans"); !errors.Is(err, domain.ErrUpstreamUnavailable) {
		t.Fatalf("expected ErrUpstreamUnavailable on 500, got %v", err)
	}

	// 4. ListPaidInvoices formatting
	invs, err := client.ListPaidInvoices(ctx, custID, "pro", 5)
	if err != nil || len(invs) != 1 {
		t.Fatalf("ListPaidInvoices: %+v, err=%v", invs, err)
	}
	inv := invs[0]
	if inv.Description != "Yearly Invoice" || inv.Amount != "£99.99" || inv.Tax != "£16.66" || inv.Status != "Paid" || inv.Date != "January 05, 2026" || inv.PaymentMethod != "pm_card_visa" {
		t.Fatalf("unexpected formatted invoice: %+v", inv)
	}

	// 5. CancelActiveSubscriptions cancels only active/past_due/trialing
	if err := client.CancelActiveSubscriptions(ctx, custID); err != nil {
		t.Fatalf("CancelActiveSubscriptions: %v", err)
	}
	mu.Lock()
	gotCancels := len(cancelledSubIDs)
	mu.Unlock()
	if gotCancels != 2 {
		t.Fatalf("expected 2 cancelled subscriptions, got %d (%v)", gotCancels, cancelledSubIDs)
	}

	// 6. Transient 500 during V1Customers.Retrieve MUST NOT create a duplicate customer
	mu.Lock()
	beforeCreateCalls := createCustomerCalls
	mu.Unlock()
	if _, _, err := client.GetOrCreateCustomer(ctx, &domain.UserRef{
		FirebaseID:       "fb_u1",
		Email:            "u1@discareer.co.uk",
		StripeCustomerID: "cus_outage",
	}); !errors.Is(err, domain.ErrUpstreamUnavailable) {
		t.Fatalf("expected ErrUpstreamUnavailable on transient retrieve 500, got %v", err)
	}
	mu.Lock()
	afterCreateCalls := createCustomerCalls
	mu.Unlock()
	if afterCreateCalls != beforeCreateCalls {
		t.Fatalf("expected 0 POST /v1/customers calls during retrieve outage, got %d", afterCreateCalls-beforeCreateCalls)
	}

	// 7. 404 resource_missing DOES recreate cleanly
	recreatedID, recreated, err := client.GetOrCreateCustomer(ctx, &domain.UserRef{
		FirebaseID:       "fb_u1",
		Email:            "u1@discareer.co.uk",
		StripeCustomerID: "cus_missing",
	})
	if err != nil || !recreated || recreatedID != "cus_recreated_1" {
		t.Fatalf("expected recreate on 404 resource_missing, got (%q, %v, %v)", recreatedID, recreated, err)
	}
}
