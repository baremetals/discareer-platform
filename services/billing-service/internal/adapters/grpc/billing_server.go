package grpcadapter

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
	billingv1 "discareer.co.uk/proto/discareer/billing/v1"
)

type BillingServer struct {
	billingv1.UnimplementedBillingServiceServer
	svc *application.BillingService
}

func NewBillingServer(svc *application.BillingService) *BillingServer {
	return &BillingServer{svc: svc}
}

func toProtoDenialReason(r domain.EntitlementDenialReason) billingv1.EntitlementDenialReason {
	switch r {
	case domain.DenialProRequired:
		return billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_PRO_REQUIRED
	case domain.DenialLimitReached:
		return billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_LIMIT_REACHED
	case domain.DenialUnconfigured:
		return billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_UNCONFIGURED
	default:
		return billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_UNSPECIFIED
	}
}

func (s *BillingServer) CheckEntitlement(ctx context.Context, req *billingv1.CheckEntitlementRequest) (*billingv1.CheckEntitlementResponse, error) {
	currentStatus := protoStatusToDomain(req.GetCurrentStatus())

	decision, err := s.svc.CheckEntitlement(
		ctx,
		req.GetUserId(),
		req.GetFirebaseId(),
		req.GetFeatureKey(),
		int(req.GetCurrentUsage()),
		currentStatus,
	)
	if errors.Is(err, domain.ErrInvalidInput) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	if errors.Is(err, domain.ErrUpstreamUnavailable) {
		return nil, status.Error(codes.Unavailable, "upstream user service unavailable")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "entitlement check failed: %v", err)
	}

	return &billingv1.CheckEntitlementResponse{
		Allowed:         decision.Allowed,
		DenialReason:    toProtoDenialReason(decision.DenialReason),
		Limit:           int32(decision.Limit),
		Message:         decision.Message,
		EffectiveStatus: domainStatusToProto(decision.EffectiveStatus),
	}, nil
}
