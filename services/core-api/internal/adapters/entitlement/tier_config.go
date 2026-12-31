package entitlement

import (
	"context"
	"fmt"
	"strings"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
)

const freeCVVersionsLimit = 5

// TierConfigChecker enforces discareer-server/app/core/entitlements.py TIER_CONFIG rules
// using user.SubscriptionStatus + live CV count. Swapped in 006 for billing-service gRPC
// without modifying internal/application/.
type TierConfigChecker struct {
	cvs ports.CVVersionRepository
}

func NewTierConfigChecker(cvs ports.CVVersionRepository) *TierConfigChecker {
	return &TierConfigChecker{cvs: cvs}
}

func (c *TierConfigChecker) Check(ctx context.Context, user *domain.User, featureKey string) error {
	if user == nil {
		return domain.ErrUnauthorized
	}
	status := strings.ToLower(strings.TrimSpace(user.SubscriptionStatus))
	isPro := status == "pro" || status == "trial"

	switch featureKey {
	case domain.FeatureCVAIRewrite, domain.FeatureCVFileUpload:
		if !isPro {
			return &domain.EntitlementError{
				Feature: featureKey,
				Message: fmt.Sprintf("'%s' requires a Pro subscription. Please upgrade your plan.", featureKey),
			}
		}
		return nil
	case domain.FeatureCVVersions:
		if isPro {
			return nil
		}
		count, err := c.cvs.CountByUserID(ctx, user.ID)
		if err != nil {
			return err
		}
		if count >= freeCVVersionsLimit {
			return &domain.EntitlementError{
				Feature: featureKey,
				Message: fmt.Sprintf("You have reached your %s limit (%d). Please upgrade your plan.", featureKey, freeCVVersionsLimit),
			}
		}
		return nil
	default:
		return &domain.EntitlementError{
			Feature: featureKey,
			Message: fmt.Sprintf("Feature '%s' is not configured.", featureKey),
		}
	}
}
