package cmsadapter_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmsadapter "discareer.co.uk/billing-service/internal/adapters/cms"
	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/cms"
)

func TestSanityProvider_TierConfigAndBillingPlans(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, `_type == "tierConfig"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"_id":  "tier_free",
					"tier": "free",
					"features": []map[string]any{
						{"key": "cv_versions", "valueType": "number", "numberValue": 3},
						{"key": "cv_ai_rewrite", "valueType": "boolean", "booleanValue": false},
					},
				},
			})
		case strings.Contains(q, `_type == "appConfig"`):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]any{
					"_id":         "billing_plans",
					"configGroup": "Billing Plans",
					"variables": []map[string]any{
						{"key": "pro", "valueType": "string", "stringValue": "discareer Pro"},
					},
				},
			})
		}
	}))
	defer srv.Close()

	provider := cmsadapter.NewSanityProvider(cms.NewClient(cms.Config{BaseURL: srv.URL, HTTPClient: srv.Client()}))
	ctx := context.Background()

	rule, found, avail := provider.GetTierFeatureRule(ctx, "free", "cv_versions")
	if !avail || !found || rule.Type != domain.EntitlementLimit || rule.LimitVal != 3 {
		t.Fatalf("unexpected cv_versions rule: (%+v, found=%v, avail=%v)", rule, found, avail)
	}

	// Feature missing from live tierConfig returns (found=false, cmsAvailable=true) -> DenialUnconfigured
	_, found, avail = provider.GetTierFeatureRule(ctx, "free", "unlisted_feature")
	if !avail || found {
		t.Fatalf("expected (found=false, avail=true) for unlisted feature, got (found=%v, avail=%v)", found, avail)
	}

	display, ok := provider.GetBillingPlanDisplayName(ctx, "pro")
	if !ok || display != "discareer Pro" {
		t.Fatalf("got display (%q, %v), want (discareer Pro, true)", display, ok)
	}

	// Unconfigured client returns cmsAvailable=false so fallback applies
	unconf := cmsadapter.NewSanityProvider(cms.NewClient(cms.Config{}))
	if _, _, avail := unconf.GetTierFeatureRule(ctx, "free", "cv_versions"); avail {
		t.Fatalf("expected avail=false when unconfigured")
	}
}
