package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	StatusFree      = "free"
	StatusTrial     = "trial"
	StatusPro       = "pro"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"
	StatusPastDue   = "past_due"

	ProviderAppStore  = "APP_STORE"
	ProviderPlayStore = "PLAY_STORE"
	ProviderStripe    = "STRIPE"
	ProviderLocal     = "LOCAL"

	MaxAuditActorRunes = 50

	MonthlyInvoiceDescription = "Monthly Invoice"
	YearlyInvoiceDescription  = "Yearly Invoice"
)

var (
	ErrUserNotFound         = errors.New("user not found")
	ErrSubscriptionNotFound = errors.New("subscription not found")
	ErrFeatureNotFound      = errors.New("feature not found")
	ErrNoBillingAccount     = errors.New("no billing account found")
	ErrStripeBadRequest     = errors.New("stripe request rejected")
	ErrUpstreamUnavailable  = errors.New("upstream service unavailable")
	ErrInvalidInput         = errors.New("invalid input")
)

type UserRef struct {
	ID                 int64
	FirebaseID         string
	Email              string
	FirstName          string
	LastName           string
	StripeCustomerID   string
	SubscriptionStatus string // lowercase: free, trial, pro, cancelled, expired, past_due
}

func (u UserRef) FullName() string {
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

type Subscription struct {
	ID                   int64
	UserID               int64
	OriginalTxID         string
	ProductID            string
	Provider             string
	PurchasedAt          time.Time
	ExpiresAt            *time.Time
	CancelledAt          *time.Time
	IsTrialPeriod        bool
	LastWebhookEventType string
	CreatedAt            int64
	UpdatedAt            int64
}

type UpsertSubscriptionInput struct {
	UserID               int64
	OriginalTxID         string
	ProductID            string
	Provider             string
	PurchasedAt          *time.Time
	ExpiresAt            *time.Time
	CancelledAt          *time.Time
	ClearCancelledAt     bool
	IsTrialPeriod        bool
	LastWebhookEventType string
	Actor                string
	NowUnix              int64
}

type SubscriptionStatusView struct {
	IsPro              bool
	SubscriptionStatus string
	TrialEligible      bool
	ExpiresAt          *time.Time
	Provider           *string
	IsTrial            bool
}

type SubscriptionHistoryItem struct {
	ProductID   *string
	PurchasedAt *time.Time
	ExpiresAt   *time.Time
	CancelledAt *time.Time
	IsTrial     bool
	Provider    string
	LastEvent   *string
}

type InvoiceItem struct {
	ID            string
	Plan          string
	Description   string
	Date          string
	Amount        string
	Status        string
	PDFURL        string
	InvoiceNumber string
	Subtotal      string
	Tax           string
	Total         string
	PaymentMethod string
}

type InvoicesResult struct {
	Items   []InvoiceItem
	Message string
}

type FeatureUsage struct {
	CVVersionCount int
	ProfileCount   int
}

type EntitlementDenialReason string

const (
	DenialNone         EntitlementDenialReason = ""
	DenialProRequired  EntitlementDenialReason = "pro_required"
	DenialLimitReached EntitlementDenialReason = "limit_reached"
	DenialUnconfigured EntitlementDenialReason = "unconfigured"
)

type EntitlementDecision struct {
	Allowed         bool
	DenialReason    EntitlementDenialReason
	Limit           int
	Message         string
	EffectiveStatus string
}

type EntitlementType string

const (
	EntitlementBoolean EntitlementType = "boolean"
	EntitlementLimit   EntitlementType = "limit"
)

type FeatureRule struct {
	Type     EntitlementType
	BoolVal  bool
	LimitVal int // -1 = unlimited
}

// LegacyCheckAccessLimits mirrors discareer-server/app/modules/billing/api.py FEATURE_LIMITS.
var LegacyCheckAccessLimits = map[string]int{
	"cv_generation":    1,
	"smart_profile":    1,
	"application_hub":  3,
	"ai_chat_messages": 20,
}

// TierConfig mirrors discareer-server/app/core/entitlements.py TIER_CONFIG.
var TierConfig = map[string]map[string]FeatureRule{
	"free": {
		"ai_chat":             {Type: EntitlementLimit, LimitVal: 5},
		"cv_versions":         {Type: EntitlementLimit, LimitVal: 5},
		"job_tracking":        {Type: EntitlementLimit, LimitVal: 5},
		"cv_ai_rewrite":       {Type: EntitlementBoolean, BoolVal: false},
		"cv_file_upload":      {Type: EntitlementBoolean, BoolVal: false},
		"career_assessment":   {Type: EntitlementBoolean, BoolVal: true},
		"job_recommendations": {Type: EntitlementBoolean, BoolVal: true},
		"post_recommendation": {Type: EntitlementBoolean, BoolVal: true},
	},
	"pro": {
		"ai_chat":             {Type: EntitlementLimit, LimitVal: -1},
		"cv_versions":         {Type: EntitlementLimit, LimitVal: -1},
		"job_tracking":        {Type: EntitlementLimit, LimitVal: -1},
		"cv_ai_rewrite":       {Type: EntitlementBoolean, BoolVal: true},
		"cv_file_upload":      {Type: EntitlementBoolean, BoolVal: true},
		"career_assessment":   {Type: EntitlementBoolean, BoolVal: true},
		"job_recommendations": {Type: EntitlementBoolean, BoolVal: true},
		"post_recommendation": {Type: EntitlementBoolean, BoolVal: true},
	},
}

func IsProStatus(status string) bool {
	s := NormalizeStatus(status)
	return s == StatusPro || s == StatusTrial
}

func NormalizeStatus(status string) string {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case StatusFree, StatusTrial, StatusPro, StatusCancelled, StatusExpired, StatusPastDue:
		return s
	default:
		return StatusFree
	}
}

func NormalizeProvider(store string) string {
	switch strings.ToUpper(strings.TrimSpace(store)) {
	case "APP_STORE", "MAC_APP_STORE":
		return ProviderAppStore
	case "PLAY_STORE":
		return ProviderPlayStore
	case "STRIPE":
		return ProviderStripe
	default:
		return ProviderLocal
	}
}

// FormatCurrency matches discareer-server/app/lib/datetime_utils.py format_currency.
func FormatCurrency(amountMinor int64, currency string) string {
	symbol := "€"
	switch strings.ToLower(strings.TrimSpace(currency)) {
	case "gbp":
		symbol = "£"
	case "usd":
		symbol = "$"
	}
	return fmt.Sprintf("%s%.2f", symbol, float64(amountMinor)/100.0)
}

func TruncateAuditActor(actor string, maxRunes int) string {
	trimmed := strings.TrimSpace(actor)
	if trimmed == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(trimmed) <= maxRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return string(runes[:maxRunes])
}
