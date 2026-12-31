package entitlement

import (
	"context"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	"discareer.co.uk/observability"
	billingv1 "discareer.co.uk/proto/discareer/billing/v1"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

const billingRPCTimeout = 2 * time.Second

// BillingGRPCChecker delegates feature entitlement checks to billing-service over gRPC.
// It uses lazy grpc.NewClient so core-api boots cleanly even while billing-service restarts,
// passes the already-loaded user SubscriptionStatus to eliminate circular callbacks,
// and fails closed (ErrUpstreamBilling -> 502) if billing-service is unreachable.
type BillingGRPCChecker struct {
	conn   *grpc.ClientConn
	client billingv1.BillingServiceClient
	cvs    ports.CVVersionRepository
}

func NewBillingGRPCChecker(target string, cvs ports.CVVersionRepository) (*BillingGRPCChecker, error) {
	opts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig": [{"round_robin":{}}]}`),
	}, observability.GRPCDialOptions()...)

	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("create billing-service gRPC client: %w", err)
	}
	return &BillingGRPCChecker{
		conn:   conn,
		client: billingv1.NewBillingServiceClient(conn),
		cvs:    cvs,
	}, nil
}

func NewBillingGRPCCheckerFromClient(client billingv1.BillingServiceClient, cvs ports.CVVersionRepository) *BillingGRPCChecker {
	return &BillingGRPCChecker{
		client: client,
		cvs:    cvs,
	}
}

func (c *BillingGRPCChecker) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *BillingGRPCChecker) Check(ctx context.Context, user *domain.User, featureKey string) error {
	if user == nil {
		return domain.ErrUnauthorized
	}

	var currentUsage int32
	if featureKey == domain.FeatureCVVersions && c.cvs != nil {
		count, err := c.cvs.CountByUserID(ctx, user.ID)
		if err != nil {
			return err
		}
		currentUsage = int32(count)
	}

	rpcCtx, cancel := context.WithTimeout(ctx, billingRPCTimeout)
	defer cancel()

	resp, err := c.client.CheckEntitlement(rpcCtx, &billingv1.CheckEntitlementRequest{
		UserId:        user.ID,
		FirebaseId:    user.FirebaseID,
		FeatureKey:    featureKey,
		CurrentUsage:  currentUsage,
		CurrentStatus: toCoreProtoStatus(user.SubscriptionStatus),
	})
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrUpstreamBilling, err)
	}
	if !resp.GetAllowed() {
		msg := strings.TrimSpace(resp.GetMessage())
		if msg == "" {
			msg = fmt.Sprintf("'%s' requires a Pro subscription. Please upgrade your plan.", featureKey)
		}
		return &domain.EntitlementError{
			Feature: featureKey,
			Message: msg,
		}
	}
	return nil
}

func toCoreProtoStatus(s string) corev1.SubscriptionStatus {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "free":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE
	case "trial":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL
	case "pro":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO
	case "cancelled":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED
	case "expired":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED
	case "past_due":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE
	default:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_UNSPECIFIED
	}
}
