package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"discareer.co.uk/billing-service/internal/adapters/memory"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
)

func newTestBillingService() (*application.BillingService, *memory.SubscriptionRepo, *memory.UserClientFake, *memory.StripeGatewayFake, *memory.FeatureUsageStub) {
	subs := memory.NewSubscriptionRepo()
	users := memory.NewUserClientFake()
	stripeFake := memory.NewStripeGatewayFake()
	usage := memory.NewFeatureUsageStub()
	svc := application.NewBillingService(subs, users, stripeFake, usage, "https://discareer.co.uk")
	return svc, subs, users, stripeFake, usage
}

func TestBillingService_GetSubscriptionStatus_AllLifecycleStates(t *testing.T) {
	ctx := context.Background()
	future := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(time.Second)
	past := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)

	t.Run("active pro subscription", func(t *testing.T) {
		svc, subs, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 1, FirebaseID: "fb_pro", SubscriptionStatus: domain.StatusPro, StripeCustomerID: "cus_1"})
		subs.Seed(domain.Subscription{
			UserID:               1,
			OriginalTxID:         "tx_1",
			ProductID:            "pro_monthly",
			Provider:             domain.ProviderStripe,
			PurchasedAt:          time.Now().UTC().Add(-time.Hour),
			ExpiresAt:            &future,
			IsTrialPeriod:        false,
			LastWebhookEventType: "INITIAL_PURCHASE",
		})

		view, err := svc.GetSubscriptionStatus(ctx, "fb_pro")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !view.IsPro || view.SubscriptionStatus != domain.StatusPro || view.TrialEligible || view.IsTrial {
			t.Fatalf("unexpected status view: %+v", view)
		}
		if view.Provider == nil || *view.Provider != domain.ProviderStripe {
			t.Fatalf("expected provider STRIPE, got %v", view.Provider)
		}
	})

	t.Run("expired trial lazily downgrades to free", func(t *testing.T) {
		svc, subs, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 2, FirebaseID: "fb_trial_exp", SubscriptionStatus: domain.StatusTrial})
		subs.Seed(domain.Subscription{
			UserID:               2,
			OriginalTxID:         "tx_trial_exp",
			ProductID:            "pro_monthly",
			Provider:             domain.ProviderAppStore,
			PurchasedAt:          past.Add(-7 * 24 * time.Hour),
			ExpiresAt:            &past,
			IsTrialPeriod:        true,
			LastWebhookEventType: "INITIAL_PURCHASE",
		})

		view, err := svc.GetSubscriptionStatus(ctx, "fb_trial_exp")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if view.IsPro || view.SubscriptionStatus != domain.StatusFree || view.TrialEligible {
			t.Fatalf("expected downgraded free & trialEligible=false, got %+v", view)
		}
		if len(users.UpdateCalls) != 1 || users.UpdateCalls[0].SubscriptionStatus != domain.StatusFree {
			t.Fatalf("expected UpdateUserBilling(free), got %+v", users.UpdateCalls)
		}
	})

	t.Run("expired non-renewing pass lazily downgrades even when core-api sync transiently fails", func(t *testing.T) {
		svc, subs, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 3, FirebaseID: "fb_nrp", SubscriptionStatus: domain.StatusPro})
		users.UpdateErr = domain.ErrUpstreamUnavailable
		subs.Seed(domain.Subscription{
			UserID:               3,
			OriginalTxID:         "tx_nrp",
			ProductID:            "pro_monthly",
			Provider:             domain.ProviderAppStore,
			PurchasedAt:          past.Add(-30 * 24 * time.Hour),
			ExpiresAt:            &past,
			IsTrialPeriod:        false,
			LastWebhookEventType: "NON_RENEWING_PURCHASE",
		})

		view, err := svc.GetSubscriptionStatus(ctx, "fb_nrp")
		if err != nil {
			t.Fatalf("expected fail-safe free return without error, got %v", err)
		}
		if view.IsPro || view.SubscriptionStatus != domain.StatusFree || !view.TrialEligible {
			t.Fatalf("expected effective free & trialEligible=true, got %+v", view)
		}
	})

	t.Run("manually granted pro without subscription record stays pro with LOCAL provider", func(t *testing.T) {
		svc, _, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 4, FirebaseID: "fb_manual_pro", SubscriptionStatus: domain.StatusPro})

		view, err := svc.GetSubscriptionStatus(ctx, "fb_manual_pro")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !view.IsPro || view.Provider == nil || *view.Provider != domain.ProviderLocal {
			t.Fatalf("expected manual PRO with LOCAL provider, got %+v", view)
		}
	})

	t.Run("free user without prior trial is trialEligible", func(t *testing.T) {
		svc, _, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 5, FirebaseID: "fb_free", SubscriptionStatus: domain.StatusFree})

		view, err := svc.GetSubscriptionStatus(ctx, "fb_free")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if view.IsPro || !view.TrialEligible || view.Provider != nil {
			t.Fatalf("unexpected free view: %+v", view)
		}
	})
}

func TestBillingService_CheckAccess(t *testing.T) {
	ctx := context.Background()
	svc, _, users, _, usage := newTestBillingService()
	users.Seed(domain.UserRef{ID: 10, FirebaseID: "fb_free", SubscriptionStatus: domain.StatusFree})
	users.Seed(domain.UserRef{ID: 11, FirebaseID: "fb_pro", SubscriptionStatus: domain.StatusPro})
	users.SetUsage(10, domain.FeatureUsage{CVVersionCount: 1, ProfileCount: 0})
	usage.Set("application_hub", 2)

	if _, err := svc.CheckAccess(ctx, "fb_free", "unknown_feature"); !errors.Is(err, domain.ErrFeatureNotFound) {
		t.Fatalf("expected ErrFeatureNotFound, got %v", err)
	}
	if ok, err := svc.CheckAccess(ctx, "fb_pro", "cv_generation"); err != nil || !ok {
		t.Fatalf("expected pro access true, got %v, %v", ok, err)
	}
	if ok, err := svc.CheckAccess(ctx, "fb_free", "cv_generation"); err != nil || ok {
		t.Fatalf("expected free cv_generation false at count 1/1, got %v, %v", ok, err)
	}
	if ok, err := svc.CheckAccess(ctx, "fb_free", "smart_profile"); err != nil || !ok {
		t.Fatalf("expected free smart_profile true at count 0/1, got %v, %v", ok, err)
	}
	if ok, err := svc.CheckAccess(ctx, "fb_free", "application_hub"); err != nil || !ok {
		t.Fatalf("expected free application_hub true at count 2/3, got %v, %v", ok, err)
	}
}

func TestBillingService_StripeCheckoutPortalInvoices(t *testing.T) {
	ctx := context.Background()

	t.Run("checkout creates customer, persists to core-api, returns URL", func(t *testing.T) {
		svc, _, users, stripeFake, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 20, FirebaseID: "fb_new", Email: "new@discareer.co.uk", SubscriptionStatus: domain.StatusFree})
		stripeFake.CustomerID = "cus_fresh_20"

		url, err := svc.CreateCheckoutSession(ctx, "fb_new", "price_monthly_123")
		if err != nil {
			t.Fatalf("CreateCheckoutSession: %v", err)
		}
		if url != stripeFake.CheckoutURL {
			t.Fatalf("got url %q, want %q", url, stripeFake.CheckoutURL)
		}
		if len(users.UpdateCalls) != 1 || users.UpdateCalls[0].StripeCustomerID != "cus_fresh_20" {
			t.Fatalf("expected UpdateUserBilling to persist cus_fresh_20, got %+v", users.UpdateCalls)
		}
	})

	t.Run("portal rejects missing customer and maps stripe errors", func(t *testing.T) {
		svc, _, users, stripeFake, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 21, FirebaseID: "fb_nocust", SubscriptionStatus: domain.StatusFree})
		if _, err := svc.CreatePortalSession(ctx, "fb_nocust"); !errors.Is(err, domain.ErrNoBillingAccount) {
			t.Fatalf("expected ErrNoBillingAccount, got %v", err)
		}

		users.Seed(domain.UserRef{ID: 22, FirebaseID: "fb_badcust", StripeCustomerID: "cus_deleted", SubscriptionStatus: domain.StatusPro})
		stripeFake.PortalErr = domain.ErrStripeBadRequest
		if _, err := svc.CreatePortalSession(ctx, "fb_badcust"); !errors.Is(err, domain.ErrStripeBadRequest) {
			t.Fatalf("expected ErrStripeBadRequest, got %v", err)
		}
	})

	t.Run("invoices gracefully returns empty slice when no customer or stripe error", func(t *testing.T) {
		svc, _, users, stripeFake, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 23, FirebaseID: "fb_nocust", SubscriptionStatus: domain.StatusFree})
		res, err := svc.GetInvoices(ctx, "fb_nocust")
		if err != nil || len(res.Items) != 0 || res.Message != "No invoices found" {
			t.Fatalf("unexpected no-customer invoices: %+v, err=%v", res, err)
		}

		users.Seed(domain.UserRef{ID: 24, FirebaseID: "fb_err", StripeCustomerID: "cus_24", SubscriptionStatus: domain.StatusPro})
		stripeFake.InvoicesErr = domain.ErrUpstreamUnavailable
		res, err = svc.GetInvoices(ctx, "fb_err")
		if err != nil || len(res.Items) != 0 || res.Message != "No invoices available" {
			t.Fatalf("unexpected error fallback invoices: %+v, err=%v", res, err)
		}
	})
}

func TestBillingService_CheckEntitlement_ZeroPingPongAndLazyDowngrade(t *testing.T) {
	ctx := context.Background()

	t.Run("uses caller-supplied currentStatus with zero GetUserByFirebaseId callback", func(t *testing.T) {
		svc, _, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 30, FirebaseID: "fb_30", SubscriptionStatus: domain.StatusFree})

		dec, err := svc.CheckEntitlement(ctx, 30, "fb_30", "cv_ai_rewrite", 0, domain.StatusFree)
		if err != nil {
			t.Fatalf("CheckEntitlement: %v", err)
		}
		if dec.Allowed || dec.DenialReason != domain.DenialProRequired {
			t.Fatalf("expected DenialProRequired, got %+v", dec)
		}
		if users.GetByFirebaseCalls != 0 {
			t.Fatalf("expected 0 GetUserByFirebaseId callbacks when currentStatus supplied, got %d", users.GetByFirebaseCalls)
		}

		// Limit reached
		dec, err = svc.CheckEntitlement(ctx, 30, "fb_30", "cv_versions", 5, domain.StatusFree)
		if err != nil || dec.Allowed || dec.DenialReason != domain.DenialLimitReached || dec.Limit != 5 {
			t.Fatalf("expected DenialLimitReached(5), got %+v, err=%v", dec, err)
		}

		// Unconfigured feature
		dec, err = svc.CheckEntitlement(ctx, 30, "fb_30", "bogus_feature", 0, domain.StatusPro)
		if err != nil || dec.Allowed || dec.DenialReason != domain.DenialUnconfigured {
			t.Fatalf("expected DenialUnconfigured, got %+v, err=%v", dec, err)
		}
	})

	t.Run("falls back to GetUserByFirebaseId when currentStatus is empty", func(t *testing.T) {
		svc, _, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 31, FirebaseID: "fb_31", SubscriptionStatus: domain.StatusPro})

		dec, err := svc.CheckEntitlement(ctx, 31, "fb_31", "cv_versions", 99, "")
		if err != nil || !dec.Allowed || dec.Limit != -1 {
			t.Fatalf("expected unlimited pro access, got %+v, err=%v", dec, err)
		}
		if users.GetByFirebaseCalls != 1 {
			t.Fatalf("expected 1 GetUserByFirebaseId fallback call, got %d", users.GetByFirebaseCalls)
		}
	})

	t.Run("expired trial fails safe to FREE even if UpdateUserBilling errors", func(t *testing.T) {
		svc, _, users, _, _ := newTestBillingService()
		users.Seed(domain.UserRef{ID: 32, FirebaseID: "fb_32", SubscriptionStatus: domain.StatusTrial})
		users.UpdateErr = domain.ErrUpstreamUnavailable

		dec, err := svc.CheckEntitlement(ctx, 32, "fb_32", "cv_ai_rewrite", 0, domain.StatusTrial)
		if err != nil {
			t.Fatalf("expected fail-safe denial without error, got %v", err)
		}
		if dec.Allowed || dec.EffectiveStatus != domain.StatusFree || dec.DenialReason != domain.DenialProRequired {
			t.Fatalf("expected denied with effectiveStatus=free, got %+v", dec)
		}
	})
}

func TestMemorySubscriptionRepo_UpsertValidation(t *testing.T) {
	repo := memory.NewSubscriptionRepo()
	if _, err := repo.Upsert(context.Background(), domain.UpsertSubscriptionInput{UserID: 0, OriginalTxID: "tx_1"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for user_id<=0, got %v", err)
	}
	if _, err := repo.Upsert(context.Background(), domain.UpsertSubscriptionInput{UserID: 1, OriginalTxID: "   "}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty original_tx_id, got %v", err)
	}
}

func TestBillingService_CMSOverridesAndFallback(t *testing.T) {
	ctx := context.Background()
	svc, _, users, stripeFake, _ := newTestBillingService()
	cmsFake := memory.NewCMSConfigFake()
	cmsFake.TierRules["free"] = map[string]domain.FeatureRule{
		"cv_versions": {Type: domain.EntitlementLimit, LimitVal: 3},
	}
	cmsFake.PlanDisplays["pro"] = "discareer Pro Plan"
	svc.WithCMSConfig(cmsFake)

	users.Seed(domain.UserRef{ID: 40, FirebaseID: "fb_40", SubscriptionStatus: domain.StatusFree})
	users.Seed(domain.UserRef{ID: 41, FirebaseID: "fb_41", SubscriptionStatus: domain.StatusPro, StripeCustomerID: "cus_41"})

	// 1. Live CMS lowers free cv_versions limit to 3 -> usage 3 denied
	dec, err := svc.CheckEntitlement(ctx, 40, "fb_40", "cv_versions", 3, domain.StatusFree)
	if err != nil || dec.Allowed || dec.DenialReason != domain.DenialLimitReached || dec.Limit != 3 {
		t.Fatalf("expected CMS limit=3 denial, got %+v, err=%v", dec, err)
	}

	// 2. cmsAvailable && !foundInCMS denies with DenialUnconfigured (Appraisal Finding #5)
	dec, err = svc.CheckEntitlement(ctx, 40, "fb_40", "cv_ai_rewrite", 0, domain.StatusFree)
	if err != nil || dec.Allowed || dec.DenialReason != domain.DenialUnconfigured {
		t.Fatalf("expected DenialUnconfigured when cmsAvailable && !foundInCMS, got %+v, err=%v", dec, err)
	}

	// 3. When CMS becomes unavailable, falls back seamlessly to static domain.TierConfig (limit=5)
	cmsFake.Available = false
	dec, err = svc.CheckEntitlement(ctx, 40, "fb_40", "cv_versions", 3, domain.StatusFree)
	if err != nil || !dec.Allowed || dec.Limit != 5 {
		t.Fatalf("expected static TIER_CONFIG fallback (limit=5, allowed=true), got %+v, err=%v", dec, err)
	}

	// 4. Billing Plans display name applied on GetInvoices
	cmsFake.Available = true
	if _, err := svc.GetInvoices(ctx, "fb_41"); err != nil {
		t.Fatalf("GetInvoices: %v", err)
	}
	if stripeFake.LastInvoicePlan != "discareer Pro Plan" {
		t.Fatalf("expected CMS display plan 'discareer Pro Plan', got %q", stripeFake.LastInvoicePlan)
	}
}
