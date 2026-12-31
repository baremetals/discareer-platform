package grpcadapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/observability"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

const defaultCoreRPCTimeout = 2 * time.Second

type UserClient struct {
	conn   *grpc.ClientConn
	client corev1.UserServiceClient
}

func NewUserClient(target string) (*UserClient, error) {
	opts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig": [{"round_robin":{}}]}`),
	}, observability.GRPCDialOptions()...)

	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("create core-api gRPC client: %w", err)
	}
	return &UserClient{
		conn:   conn,
		client: corev1.NewUserServiceClient(conn),
	}, nil
}

func NewUserClientFromProto(client corev1.UserServiceClient) *UserClient {
	return &UserClient{client: client}
}

func (c *UserClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func protoStatusToDomain(s corev1.SubscriptionStatus) string {
	switch s {
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE:
		return domain.StatusFree
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL:
		return domain.StatusTrial
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO:
		return domain.StatusPro
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED:
		return domain.StatusCancelled
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED:
		return domain.StatusExpired
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE:
		return domain.StatusPastDue
	default:
		return ""
	}
}

func domainStatusToProto(s string) corev1.SubscriptionStatus {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case domain.StatusFree:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE
	case domain.StatusTrial:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL
	case domain.StatusPro:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO
	case domain.StatusCancelled:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED
	case domain.StatusExpired:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED
	case domain.StatusPastDue:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE
	default:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_UNSPECIFIED
	}
}

func protoUserToDomain(u *corev1.UserSummary) *domain.UserRef {
	if u == nil {
		return nil
	}
	statusStr := protoStatusToDomain(u.GetSubscriptionStatus())
	if statusStr == "" {
		statusStr = domain.StatusFree
	}
	return &domain.UserRef{
		ID:                 u.GetId(),
		FirebaseID:         u.GetFirebaseId(),
		Email:              u.GetEmail(),
		FirstName:          u.GetFirstName(),
		LastName:           u.GetLastName(),
		StripeCustomerID:   u.GetStripeCustomerId(),
		SubscriptionStatus: statusStr,
	}
}

func mapGRPCError(err error) error {
	if status.Code(err) == codes.NotFound {
		return domain.ErrUserNotFound
	}
	return fmt.Errorf("%w: %v", domain.ErrUpstreamUnavailable, err)
}

func (c *UserClient) GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, defaultCoreRPCTimeout)
	defer cancel()

	resp, err := c.client.GetUserByFirebaseId(rpcCtx, &corev1.GetUserByFirebaseIdRequest{
		FirebaseId: firebaseID,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	if resp.GetUser() == nil {
		return nil, domain.ErrUserNotFound
	}
	return protoUserToDomain(resp.GetUser()), nil
}

func (c *UserClient) GetUserByID(ctx context.Context, userID int64) (*domain.UserRef, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, defaultCoreRPCTimeout)
	defer cancel()

	resp, err := c.client.GetUserById(rpcCtx, &corev1.GetUserByIdRequest{
		UserId: userID,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	if resp.GetUser() == nil {
		return nil, domain.ErrUserNotFound
	}
	return protoUserToDomain(resp.GetUser()), nil
}

func (c *UserClient) UpdateUserBilling(ctx context.Context, userID int64, subscriptionStatus, stripeCustomerID string) (*domain.UserRef, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, defaultCoreRPCTimeout)
	defer cancel()

	resp, err := c.client.UpdateUserBilling(rpcCtx, &corev1.UpdateUserBillingRequest{
		UserId:             userID,
		SubscriptionStatus: domainStatusToProto(subscriptionStatus),
		StripeCustomerId:   strings.TrimSpace(stripeCustomerID),
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return protoUserToDomain(resp.GetUser()), nil
}

func (c *UserClient) GetUserFeatureUsage(ctx context.Context, userID int64) (domain.FeatureUsage, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, defaultCoreRPCTimeout)
	defer cancel()

	resp, err := c.client.GetUserFeatureUsage(rpcCtx, &corev1.GetUserFeatureUsageRequest{
		UserId: userID,
	})
	if err != nil {
		return domain.FeatureUsage{}, mapGRPCError(err)
	}
	return domain.FeatureUsage{
		CVVersionCount: int(resp.GetCvVersionCount()),
		ProfileCount:   int(resp.GetProfileCount()),
	}, nil
}
