package cmsadapter

import (
	"context"
	"log/slog"
	"strings"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/cms"
)

const billingPlansConfigGroup = "Billing Plans"

type SanityProvider struct {
	client *cms.Client
}

func NewSanityProvider(client *cms.Client) *SanityProvider {
	return &SanityProvider{client: client}
}

// GetTierFeatureRule fetches the tierConfig document from Sanity.
// When Sanity is unconfigured, errors out, or has no tierConfig document, cmsAvailable=false
// so the caller falls back to domain.TierConfig defaults.
// When Sanity returns a tierConfig document (cmsAvailable=true) and featureKey is absent,
// foundInCMS=false so CheckEntitlement denies with DenialUnconfigured (Appraisal Finding #5).
func (p *SanityProvider) GetTierFeatureRule(ctx context.Context, tier, featureKey string) (domain.FeatureRule, bool, bool) {
	if p == nil || p.client == nil || !p.client.IsConfigured() {
		return domain.FeatureRule{}, false, false
	}
	cfg, err := p.client.GetTierConfig(ctx, tier)
	if err != nil {
		slog.Warn("sanity tierConfig fetch failed; falling back to static TIER_CONFIG", "tier", tier, "err", err)
		return domain.FeatureRule{}, false, false
	}
	if cfg == nil {
		return domain.FeatureRule{}, false, false
	}
	for _, f := range cfg.Features {
		if f.Key != featureKey {
			continue
		}
		if strings.EqualFold(f.ValueType, "boolean") {
			return domain.FeatureRule{
				Type:    domain.EntitlementBoolean,
				BoolVal: f.BooleanValue,
			}, true, true
		}
		return domain.FeatureRule{
			Type:     domain.EntitlementLimit,
			LimitVal: int(f.NumberValue),
		}, true, true
	}
	return domain.FeatureRule{}, false, true
}

func (p *SanityProvider) GetBillingPlanDisplayName(ctx context.Context, planKey string) (string, bool) {
	if p == nil || p.client == nil || !p.client.IsConfigured() {
		return "", false
	}
	cfg, err := p.client.GetAppConfig(ctx, billingPlansConfigGroup)
	if err != nil {
		slog.Warn("sanity Billing Plans fetch failed; using fallback plan name", "plan", planKey, "err", err)
		return "", false
	}
	if cfg == nil {
		return "", false
	}
	for _, v := range cfg.Variables {
		if v.Key == planKey && strings.EqualFold(v.ValueType, "string") {
			if name := strings.TrimSpace(v.StringValue); name != "" {
				return name, true
			}
		}
	}
	return "", false
}
