package cmsadapter_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"discareer.co.uk/cms"
	cmsadapter "discareer.co.uk/core-api/internal/adapters/cms"
)

func TestOnboardingProvider_ResolvesChannelAndFallbacks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("$group") != `"Onboarding  Policies"` {
			t.Errorf("expected double-space group name, got %s", r.URL.Query().Get("$group"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{
				"_id":         "onboarding_cfg",
				"configGroup": "Onboarding  Policies",
				"onboardingPolicies": []map[string]any{
					{"key": "default_signup", "status": "FREE", "trialDays": 0},
					{"key": "student_campaign", "status": "trial", "trialDays": 14},
				},
			},
		})
	}))
	defer srv.Close()

	provider := cmsadapter.NewOnboardingProvider(cms.NewClient(cms.Config{BaseURL: srv.URL, HTTPClient: srv.Client()}))
	ctx := context.Background()

	// camelCase channel normalizes to snake_case and matches
	got := provider.ResolveOnboardingPolicy(ctx, "studentCampaign")
	if got.Status != "TRIAL" || got.TrialDays != 14 {
		t.Fatalf("got %+v, want {TRIAL 14}", got)
	}

	// Unknown channel reverts to default_signup
	got = provider.ResolveOnboardingPolicy(ctx, "unknownPromo")
	if got.Status != "FREE" || got.TrialDays != 0 {
		t.Fatalf("got %+v, want {FREE 0}", got)
	}

	// Unconfigured client safely defaults to FREE
	unconf := cmsadapter.NewOnboardingProvider(cms.NewClient(cms.Config{}))
	got = unconf.ResolveOnboardingPolicy(ctx, "studentCampaign")
	if got.Status != "FREE" || got.TrialDays != 0 {
		t.Fatalf("unconfigured got %+v, want {FREE 0}", got)
	}
}
