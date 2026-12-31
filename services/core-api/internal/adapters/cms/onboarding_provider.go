package cmsadapter

import (
	"context"
	"log/slog"
	"strings"

	"discareer.co.uk/cms"
	"discareer.co.uk/core-api/internal/domain"
)

const (
	// Exact Sanity configGroup name from discareer-server (note double space).
	onboardingPoliciesGroup = "Onboarding  Policies"
	defaultSignupKey        = "default_signup"
)

type OnboardingProvider struct {
	client *cms.Client
}

func NewOnboardingProvider(client *cms.Client) *OnboardingProvider {
	return &OnboardingProvider{client: client}
}

func (p *OnboardingProvider) ResolveOnboardingPolicy(ctx context.Context, channel string) domain.OnboardingPolicy {
	fallback := domain.OnboardingPolicy{Status: "FREE", TrialDays: 0}
	if p == nil || p.client == nil || !p.client.IsConfigured() {
		return fallback
	}

	cfg, err := p.client.GetAppConfig(ctx, onboardingPoliciesGroup)
	if err != nil {
		slog.Warn("failed to resolve sanity onboarding policies; defaulting to FREE", "channel", channel, "err", err)
		return fallback
	}
	if cfg == nil || len(cfg.OnboardingPolicies) == 0 {
		return fallback
	}

	targetKey := domain.CamelToSnake(channel)
	if targetKey == "" {
		targetKey = defaultSignupKey
	}

	matched := findPolicy(cfg.OnboardingPolicies, targetKey)
	if matched == nil && targetKey != defaultSignupKey {
		slog.Warn("onboarding channel not found in sanity; reverting to default_signup", "channel", targetKey)
		matched = findPolicy(cfg.OnboardingPolicies, defaultSignupKey)
	}
	if matched == nil {
		return fallback
	}

	status := strings.ToUpper(strings.TrimSpace(matched.Status))
	if status == "" {
		status = "FREE"
	}
	trialDays := matched.TrialDays
	if trialDays < 0 {
		trialDays = 0
	}
	return domain.OnboardingPolicy{
		Status:    status,
		TrialDays: trialDays,
	}
}

func findPolicy(policies []cms.OnboardingPolicy, key string) *cms.OnboardingPolicy {
	for i := range policies {
		if policies[i].Key == key {
			return &policies[i]
		}
	}
	return nil
}
