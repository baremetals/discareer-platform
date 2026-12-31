package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/billing-service/internal/ports"
)

const defaultInvoiceLimit = 5

type BillingService struct {
	subs      ports.SubscriptionRepository
	users     ports.UserClient
	stripe    ports.StripeGateway
	usageStub ports.FeatureUsageProvider
	cms       ports.CMSConfigProvider
	domainURL string
}

func NewBillingService(
	subs ports.SubscriptionRepository,
	users ports.UserClient,
	stripe ports.StripeGateway,
	usageStub ports.FeatureUsageProvider,
	domainURL string,
) *BillingService {
	cleanDomain := strings.TrimRight(strings.TrimSpace(domainURL), "/")
	if cleanDomain == "" {
		cleanDomain = "https://discareer.co.uk"
	}
	return &BillingService{
		subs:      subs,
		users:     users,
		stripe:    stripe,
		usageStub: usageStub,
		domainURL: cleanDomain,
	}
}

func (s *BillingService) WithCMSConfig(provider ports.CMSConfigProvider) *BillingService {
	s.cms = provider
	return s
}

// resolveEffectiveStatus checks for expired TRIAL or expired Apple NON_RENEWING_PURCHASE passes
// and lazily downgrades to FREE. Per Appraisal Finding #5, if UpdateUserBilling(FREE) fails
// transiently, it logs a warning and still enforces/returns effective FREE.
func (s *BillingService) resolveEffectiveStatus(
	ctx context.Context,
	userID int64,
	currentStatus string,
) (effectiveStatus string, activeSub *domain.Subscription, pastSubs []domain.Subscription, err error) {
	status := domain.NormalizeStatus(currentStatus)

	activeSub, err = s.subs.GetActiveByUserID(ctx, userID)
	if err != nil && !errors.Is(err, domain.ErrSubscriptionNotFound) {
		return "", nil, nil, err
	}
	if errors.Is(err, domain.ErrSubscriptionNotFound) {
		activeSub = nil
		err = nil
	}

	if status == domain.StatusTrial && activeSub == nil {
		if _, uErr := s.users.UpdateUserBilling(ctx, userID, domain.StatusFree, ""); uErr != nil {
			slog.Warn("lazy trial downgrade failed to sync core-api; enforcing effective free", "user_id", userID, "err", uErr)
		}
		return domain.StatusFree, nil, nil, nil
	}

	if status == domain.StatusPro && activeSub == nil {
		pastSubs, err = s.subs.ListByUserID(ctx, userID)
		if err != nil {
			return "", nil, nil, err
		}
		if len(pastSubs) > 0 {
			latest := pastSubs[0]
			if strings.EqualFold(latest.LastWebhookEventType, "NON_RENEWING_PURCHASE") && latest.ExpiresAt != nil {
				if _, uErr := s.users.UpdateUserBilling(ctx, userID, domain.StatusFree, ""); uErr != nil {
					slog.Warn("lazy non-renewing downgrade failed to sync core-api; enforcing effective free", "user_id", userID, "err", uErr)
				}
				return domain.StatusFree, nil, pastSubs, nil
			}
		}
	}

	return status, activeSub, pastSubs, nil
}

func (s *BillingService) GetSubscriptionStatus(ctx context.Context, firebaseID string) (*domain.SubscriptionStatusView, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}

	effectiveStatus, activeSub, pastSubs, err := s.resolveEffectiveStatus(ctx, user.ID, user.SubscriptionStatus)
	if err != nil {
		return nil, err
	}

	isPro := domain.IsProStatus(effectiveStatus)

	trialEligible := false
	if effectiveStatus == domain.StatusFree {
		if pastSubs == nil {
			pastSubs, err = s.subs.ListByUserID(ctx, user.ID)
			if err != nil {
				return nil, err
			}
		}
		hasHadTrial := false
		for _, sub := range pastSubs {
			if sub.IsTrialPeriod {
				hasHadTrial = true
				break
			}
		}
		trialEligible = !hasHadTrial
	}

	var provider *string
	if activeSub != nil {
		p := activeSub.Provider
		provider = &p
	} else if isPro {
		p := domain.ProviderLocal
		if strings.TrimSpace(user.StripeCustomerID) != "" {
			p = domain.ProviderStripe
		}
		provider = &p
	}

	view := &domain.SubscriptionStatusView{
		IsPro:              isPro,
		SubscriptionStatus: effectiveStatus,
		TrialEligible:      trialEligible,
		Provider:           provider,
	}
	if activeSub != nil {
		view.ExpiresAt = activeSub.ExpiresAt
		view.IsTrial = activeSub.IsTrialPeriod
	}
	return view, nil
}

func (s *BillingService) GetSubscriptionHistory(ctx context.Context, firebaseID string) ([]domain.SubscriptionHistoryItem, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return nil, err
	}
	subs, err := s.subs.ListByUserID(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	items := make([]domain.SubscriptionHistoryItem, 0, len(subs))
	for _, sub := range subs {
		var prodPtr *string
		if sub.ProductID != "" {
			p := sub.ProductID
			prodPtr = &p
		}
		pAt := sub.PurchasedAt
		var lastEventPtr *string
		if sub.LastWebhookEventType != "" {
			le := sub.LastWebhookEventType
			lastEventPtr = &le
		}
		items = append(items, domain.SubscriptionHistoryItem{
			ProductID:   prodPtr,
			PurchasedAt: &pAt,
			ExpiresAt:   sub.ExpiresAt,
			CancelledAt: sub.CancelledAt,
			IsTrial:     sub.IsTrialPeriod,
			Provider:    sub.Provider,
			LastEvent:   lastEventPtr,
		})
	}
	return items, nil
}

func (s *BillingService) CheckAccess(ctx context.Context, firebaseID, featureName string) (bool, error) {
	limit, ok := domain.LegacyCheckAccessLimits[featureName]
	if !ok {
		return false, fmt.Errorf("%w: %s", domain.ErrFeatureNotFound, featureName)
	}

	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return false, err
	}
	effectiveStatus, _, _, err := s.resolveEffectiveStatus(ctx, user.ID, user.SubscriptionStatus)
	if err != nil {
		return false, err
	}
	if domain.IsProStatus(effectiveStatus) {
		return true, nil
	}

	var usage int
	switch featureName {
	case "cv_generation":
		fu, err := s.users.GetUserFeatureUsage(ctx, user.ID)
		if err != nil {
			return false, err
		}
		usage = fu.CVVersionCount
	case "smart_profile":
		fu, err := s.users.GetUserFeatureUsage(ctx, user.ID)
		if err != nil {
			return false, err
		}
		usage = fu.ProfileCount
	default:
		if s.usageStub != nil {
			usage, err = s.usageStub.GetFeatureUsage(ctx, user.ID, featureName)
			if err != nil {
				return false, err
			}
		} else {
			slog.Warn("feature usage provider not configured for unmigrated domain; defaulting to 0", "feature", featureName, "user_id", user.ID)
		}
	}

	return usage < limit, nil
}

func (s *BillingService) CreateCheckoutSession(ctx context.Context, firebaseID, priceID string) (string, error) {
	priceID = strings.TrimSpace(priceID)
	if priceID == "" {
		return "", fmt.Errorf("%w: priceId is required", domain.ErrInvalidInput)
	}
	if s.stripe == nil || !s.stripe.IsConfigured() {
		return "", fmt.Errorf("%w: stripe is not configured", domain.ErrUpstreamUnavailable)
	}

	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return "", err
	}

	customerID, created, err := s.stripe.GetOrCreateCustomer(ctx, user)
	if err != nil {
		return "", err
	}
	if created || customerID != user.StripeCustomerID {
		if _, err := s.users.UpdateUserBilling(ctx, user.ID, "", customerID); err != nil {
			return "", err
		}
	}

	successURL := s.domainURL + "/dashboard/subscriptions?payment=success"
	cancelURL := s.domainURL + "/dashboard/subscriptions?payment=cancelled"
	return s.stripe.CreateCheckoutSession(ctx, customerID, user.FirebaseID, priceID, successURL, cancelURL)
}

func (s *BillingService) CreatePortalSession(ctx context.Context, firebaseID string) (string, error) {
	if s.stripe == nil || !s.stripe.IsConfigured() {
		return "", fmt.Errorf("%w: stripe is not configured", domain.ErrUpstreamUnavailable)
	}

	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(user.StripeCustomerID) == "" {
		return "", domain.ErrNoBillingAccount
	}

	returnURL := s.domainURL + "/dashboard/settings?tab=plans"
	return s.stripe.CreatePortalSession(ctx, user.StripeCustomerID, returnURL)
}

func (s *BillingService) GetInvoices(ctx context.Context, firebaseID string) (domain.InvoicesResult, error) {
	user, err := s.users.GetUserByFirebaseID(ctx, firebaseID)
	if err != nil {
		return domain.InvoicesResult{}, err
	}
	if strings.TrimSpace(user.StripeCustomerID) == "" || s.stripe == nil || !s.stripe.IsConfigured() {
		return domain.InvoicesResult{
			Items:   []domain.InvoiceItem{},
			Message: "No invoices found",
		}, nil
	}

	planName := domain.NormalizeStatus(user.SubscriptionStatus)
	if s.cms != nil {
		if displayName, ok := s.cms.GetBillingPlanDisplayName(ctx, planName); ok {
			planName = displayName
		}
	}
	items, err := s.stripe.ListPaidInvoices(ctx, user.StripeCustomerID, planName, defaultInvoiceLimit)
	if err != nil {
		slog.Warn("stripe invoice retrieval failed", "user_id", user.ID, "err", err)
		return domain.InvoicesResult{
			Items:   []domain.InvoiceItem{},
			Message: "No invoices available",
		}, nil
	}
	if items == nil {
		items = []domain.InvoiceItem{}
	}
	return domain.InvoicesResult{
		Items:   items,
		Message: "Invoices retrieved successfully",
	}, nil
}

// CheckEntitlement evaluates east-west gRPC entitlement checks.
// When currentStatus is supplied by the caller (e.g. core-api), it avoids a circular callback RPC
// to core-api.GetUserByFirebaseId and resolves lazy expiry directly against local subscriptions.
func (s *BillingService) CheckEntitlement(
	ctx context.Context,
	userID int64,
	firebaseID, featureKey string,
	currentUsage int,
	currentStatus string,
) (domain.EntitlementDecision, error) {
	featureKey = strings.TrimSpace(featureKey)
	if featureKey == "" || (userID <= 0 && strings.TrimSpace(firebaseID) == "") {
		return domain.EntitlementDecision{}, fmt.Errorf("%w: user identifier and feature_key are required", domain.ErrInvalidInput)
	}

	status := strings.ToLower(strings.TrimSpace(currentStatus))
	if status == "" || userID <= 0 {
		var user *domain.UserRef
		var err error
		if strings.TrimSpace(firebaseID) != "" {
			user, err = s.users.GetUserByFirebaseID(ctx, firebaseID)
		} else {
			user, err = s.users.GetUserByID(ctx, userID)
		}
		if err != nil {
			return domain.EntitlementDecision{}, err
		}
		userID = user.ID
		status = user.SubscriptionStatus
	}

	effectiveStatus, _, _, err := s.resolveEffectiveStatus(ctx, userID, status)
	if err != nil {
		return domain.EntitlementDecision{}, err
	}

	tier := "free"
	if domain.IsProStatus(effectiveStatus) {
		tier = "pro"
	}

	var rule domain.FeatureRule
	var exists bool
	if s.cms != nil {
		cmsRule, foundInCMS, cmsAvailable := s.cms.GetTierFeatureRule(ctx, tier, featureKey)
		if cmsAvailable {
			rule, exists = cmsRule, foundInCMS
		} else {
			rule, exists = domain.TierConfig[tier][featureKey]
		}
	} else {
		rule, exists = domain.TierConfig[tier][featureKey]
	}
	if !exists {
		return domain.EntitlementDecision{
			Allowed:         false,
			DenialReason:    domain.DenialUnconfigured,
			Message:         fmt.Sprintf("Feature '%s' is not configured.", featureKey),
			EffectiveStatus: effectiveStatus,
		}, nil
	}

	if rule.Type == domain.EntitlementBoolean {
		if !rule.BoolVal {
			return domain.EntitlementDecision{
				Allowed:         false,
				DenialReason:    domain.DenialProRequired,
				Message:         fmt.Sprintf("'%s' requires a Pro subscription. Please upgrade your plan.", featureKey),
				EffectiveStatus: effectiveStatus,
			}, nil
		}
		return domain.EntitlementDecision{
			Allowed:         true,
			EffectiveStatus: effectiveStatus,
		}, nil
	}

	// LIMIT type
	if rule.LimitVal == -1 {
		return domain.EntitlementDecision{
			Allowed:         true,
			Limit:           -1,
			EffectiveStatus: effectiveStatus,
		}, nil
	}
	if currentUsage >= rule.LimitVal {
		return domain.EntitlementDecision{
			Allowed:         false,
			DenialReason:    domain.DenialLimitReached,
			Limit:           rule.LimitVal,
			Message:         fmt.Sprintf("You have reached your %s limit (%d). Please upgrade your plan.", featureKey, rule.LimitVal),
			EffectiveStatus: effectiveStatus,
		}, nil
	}

	return domain.EntitlementDecision{
		Allowed:         true,
		Limit:           rule.LimitVal,
		EffectiveStatus: effectiveStatus,
	}, nil
}
