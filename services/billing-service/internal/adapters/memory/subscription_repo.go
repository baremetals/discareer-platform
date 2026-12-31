package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"discareer.co.uk/billing-service/internal/domain"
)

type SubscriptionRepo struct {
	mu      sync.Mutex
	subs    map[string]domain.Subscription // keyed by OriginalTxID
	nextID  int64
	failErr error
}

func NewSubscriptionRepo() *SubscriptionRepo {
	return &SubscriptionRepo{
		subs:   make(map[string]domain.Subscription),
		nextID: 1,
	}
}

func (r *SubscriptionRepo) SetFailErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failErr = err
}

func (r *SubscriptionRepo) Seed(sub domain.Subscription) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sub.ID == 0 {
		sub.ID = r.nextID
		r.nextID++
	} else if sub.ID >= r.nextID {
		r.nextID = sub.ID + 1
	}
	if sub.OriginalTxID == "" {
		sub.OriginalTxID = "tx_" + string(rune('a'+sub.ID))
	}
	r.subs[sub.OriginalTxID] = sub
}

func (r *SubscriptionRepo) GetActiveByUserID(_ context.Context, userID int64) (*domain.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failErr != nil {
		return nil, r.failErr
	}
	now := time.Now().UTC()
	var candidates []domain.Subscription
	for _, s := range r.subs {
		if s.UserID == userID && (s.ExpiresAt == nil || s.ExpiresAt.After(now)) {
			candidates = append(candidates, s)
		}
	}
	if len(candidates) == 0 {
		return nil, domain.ErrSubscriptionNotFound
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].PurchasedAt.After(candidates[j].PurchasedAt)
	})
	cp := candidates[0]
	return &cp, nil
}

func (r *SubscriptionRepo) ListByUserID(_ context.Context, userID int64) ([]domain.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failErr != nil {
		return nil, r.failErr
	}
	out := []domain.Subscription{}
	for _, s := range r.subs {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].PurchasedAt.After(out[j].PurchasedAt)
	})
	return out, nil
}

func (r *SubscriptionRepo) GetByOriginalTxID(_ context.Context, originalTxID string) (*domain.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failErr != nil {
		return nil, r.failErr
	}
	sub, ok := r.subs[originalTxID]
	if !ok {
		return nil, domain.ErrSubscriptionNotFound
	}
	cp := sub
	return &cp, nil
}

func (r *SubscriptionRepo) Upsert(_ context.Context, in domain.UpsertSubscriptionInput) (*domain.Subscription, error) {
	txID := strings.TrimSpace(in.OriginalTxID)
	if in.UserID <= 0 || txID == "" {
		return nil, fmt.Errorf("%w: user_id and original_tx_id are required", domain.ErrInvalidInput)
	}
	in.OriginalTxID = txID
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failErr != nil {
		return nil, r.failErr
	}
	nowUnix := in.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().UTC().Unix()
	}
	existing, exists := r.subs[in.OriginalTxID]
	if !exists {
		pAt := time.Unix(nowUnix, 0).UTC()
		if in.PurchasedAt != nil {
			pAt = in.PurchasedAt.UTC()
		}
		sub := domain.Subscription{
			ID:                   r.nextID,
			UserID:               in.UserID,
			OriginalTxID:         in.OriginalTxID,
			ProductID:            strings.TrimSpace(in.ProductID),
			Provider:             domain.NormalizeProvider(in.Provider),
			PurchasedAt:          pAt,
			ExpiresAt:            in.ExpiresAt,
			CancelledAt:          in.CancelledAt,
			IsTrialPeriod:        in.IsTrialPeriod,
			LastWebhookEventType: in.LastWebhookEventType,
			CreatedAt:            nowUnix,
			UpdatedAt:            nowUnix,
		}
		r.nextID++
		r.subs[in.OriginalTxID] = sub
		cp := sub
		return &cp, nil
	}
	if p := strings.TrimSpace(in.ProductID); p != "" {
		existing.ProductID = p
	}
	if in.Provider != "" {
		existing.Provider = domain.NormalizeProvider(in.Provider)
	}
	if in.PurchasedAt != nil {
		existing.PurchasedAt = in.PurchasedAt.UTC()
	}
	if in.ExpiresAt != nil {
		t := in.ExpiresAt.UTC()
		existing.ExpiresAt = &t
	}
	if in.ClearCancelledAt {
		existing.CancelledAt = nil
	} else if in.CancelledAt != nil {
		t := in.CancelledAt.UTC()
		existing.CancelledAt = &t
	}
	existing.IsTrialPeriod = in.IsTrialPeriod
	if in.LastWebhookEventType != "" {
		existing.LastWebhookEventType = in.LastWebhookEventType
	}
	existing.UpdatedAt = nowUnix
	r.subs[in.OriginalTxID] = existing
	cp := existing
	return &cp, nil
}

type UserClientFake struct {
	mu                 sync.Mutex
	byFirebase         map[string]*domain.UserRef
	byID               map[int64]*domain.UserRef
	usageByUserID      map[int64]domain.FeatureUsage
	GetByFirebaseCalls int
	UpdateCalls        []UpdateBillingCall
	GetErr             error
	UpdateErr          error
	UsageErr           error
}

type UpdateBillingCall struct {
	UserID             int64
	SubscriptionStatus string
	StripeCustomerID   string
}

func NewUserClientFake() *UserClientFake {
	return &UserClientFake{
		byFirebase:    make(map[string]*domain.UserRef),
		byID:          make(map[int64]*domain.UserRef),
		usageByUserID: make(map[int64]domain.FeatureUsage),
	}
}

func (f *UserClientFake) Seed(u domain.UserRef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := u
	f.byFirebase[u.FirebaseID] = &cp
	f.byID[u.ID] = &cp
}

func (f *UserClientFake) SetUsage(userID int64, usage domain.FeatureUsage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.usageByUserID[userID] = usage
}

func (f *UserClientFake) GetUserByFirebaseID(_ context.Context, firebaseID string) (*domain.UserRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.GetByFirebaseCalls++
	if f.GetErr != nil {
		return nil, f.GetErr
	}
	u, ok := f.byFirebase[firebaseID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

func (f *UserClientFake) GetUserByID(_ context.Context, userID int64) (*domain.UserRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.GetErr != nil {
		return nil, f.GetErr
	}
	u, ok := f.byID[userID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

func (f *UserClientFake) UpdateUserBilling(_ context.Context, userID int64, subscriptionStatus, stripeCustomerID string) (*domain.UserRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.UpdateCalls = append(f.UpdateCalls, UpdateBillingCall{
		UserID:             userID,
		SubscriptionStatus: subscriptionStatus,
		StripeCustomerID:   stripeCustomerID,
	})
	if f.UpdateErr != nil {
		return nil, f.UpdateErr
	}
	u, ok := f.byID[userID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	if subscriptionStatus != "" {
		u.SubscriptionStatus = domain.NormalizeStatus(subscriptionStatus)
	}
	if stripeCustomerID != "" {
		u.StripeCustomerID = stripeCustomerID
	}
	cp := *u
	return &cp, nil
}

func (f *UserClientFake) GetUserFeatureUsage(_ context.Context, userID int64) (domain.FeatureUsage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.UsageErr != nil {
		return domain.FeatureUsage{}, f.UsageErr
	}
	return f.usageByUserID[userID], nil
}

type StripeGatewayFake struct {
	mu                sync.Mutex
	Configured        bool
	CustomerID        string
	CustomerCreated   bool
	CustomerErr       error
	CheckoutURL       string
	CheckoutErr       error
	PortalURL         string
	PortalErr         error
	Invoices          []domain.InvoiceItem
	LastInvoicePlan   string
	InvoicesErr       error
	CancelErr         error
	CancelledCustomer []string
}

func NewStripeGatewayFake() *StripeGatewayFake {
	return &StripeGatewayFake{
		Configured:  true,
		CustomerID:  "cus_test_123",
		CheckoutURL: "https://checkout.stripe.com/c/pay/cs_test_123",
		PortalURL:   "https://billing.stripe.com/p/session/bps_test_123",
	}
}

func (f *StripeGatewayFake) IsConfigured() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Configured
}

func (f *StripeGatewayFake) GetOrCreateCustomer(_ context.Context, user *domain.UserRef) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CustomerErr != nil {
		return "", false, f.CustomerErr
	}
	if user.StripeCustomerID != "" && !f.CustomerCreated {
		return user.StripeCustomerID, false, nil
	}
	return f.CustomerID, true, nil
}

func (f *StripeGatewayFake) CreateCheckoutSession(_ context.Context, _, _, _, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CheckoutErr != nil {
		return "", f.CheckoutErr
	}
	return f.CheckoutURL, nil
}

func (f *StripeGatewayFake) CreatePortalSession(_ context.Context, _, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.PortalErr != nil {
		return "", f.PortalErr
	}
	return f.PortalURL, nil
}

func (f *StripeGatewayFake) ListPaidInvoices(_ context.Context, _, planName string, _ int64) ([]domain.InvoiceItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastInvoicePlan = planName
	if f.InvoicesErr != nil {
		return nil, f.InvoicesErr
	}
	out := make([]domain.InvoiceItem, len(f.Invoices))
	copy(out, f.Invoices)
	return out, nil
}

func (f *StripeGatewayFake) CancelActiveSubscriptions(_ context.Context, customerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CancelledCustomer = append(f.CancelledCustomer, customerID)
	return f.CancelErr
}

type FeatureUsageStub struct {
	mu    sync.Mutex
	usage map[string]int
	err   error
}

func NewFeatureUsageStub() *FeatureUsageStub {
	return &FeatureUsageStub{usage: make(map[string]int)}
}

func (s *FeatureUsageStub) Set(feature string, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage[feature] = count
}

func (s *FeatureUsageStub) GetFeatureUsage(_ context.Context, _ int64, featureName string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	return s.usage[featureName], nil
}

type CMSConfigFake struct {
	mu           sync.Mutex
	Available    bool
	TierRules    map[string]map[string]domain.FeatureRule
	PlanDisplays map[string]string
}

func NewCMSConfigFake() *CMSConfigFake {
	return &CMSConfigFake{
		Available:    true,
		TierRules:    map[string]map[string]domain.FeatureRule{},
		PlanDisplays: map[string]string{},
	}
}

func (f *CMSConfigFake) GetTierFeatureRule(_ context.Context, tier, featureKey string) (domain.FeatureRule, bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.Available {
		return domain.FeatureRule{}, false, false
	}
	if features, ok := f.TierRules[tier]; ok {
		if rule, found := features[featureKey]; found {
			return rule, true, true
		}
	}
	return domain.FeatureRule{}, false, true
}

func (f *CMSConfigFake) GetBillingPlanDisplayName(_ context.Context, planKey string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.Available {
		return "", false
	}
	name, ok := f.PlanDisplays[planKey]
	return name, ok && name != ""
}
