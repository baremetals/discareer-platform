package grpcadapter

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"discareer.co.uk/billing-service/internal/domain"
	"discareer.co.uk/observability"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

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
		return nil, fmt.Errorf("create core-api grpc client: %w", err)
	}
	return &UserClient{
		conn:   conn,
		client: corev1.NewUserServiceClient(conn),
	}, nil
}

func (c *UserClient) Close() error {
	return c.conn.Close()
}

func fromProtoStatus(s corev1.SubscriptionStatus) string {
	switch s {
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE:
		return "FREE"
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL:
		return "TRIAL"
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO:
		return "PRO"
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED:
		return "CANCELLED"
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED:
		return "EXPIRED"
	default:
		return "FREE"
	}
}

func (c *UserClient) GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error) {
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	resp, err := c.client.GetUserByFirebaseId(callCtx, &corev1.GetUserByFirebaseIdRequest{
		FirebaseId: firebaseID,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, domain.ErrUserNotFound
		}
		return nil, fmt.Errorf("%w: %v", domain.ErrUpstreamUnavailable, err)
	}

	u := resp.GetUser()
	return &domain.UserRef{
		ID:                 u.GetId(),
		FirebaseID:         u.GetFirebaseId(),
		Email:              u.GetEmail(),
		StripeCustomerID:   u.GetStripeCustomerId(),
		SubscriptionStatus: fromProtoStatus(u.GetSubscriptionStatus()),
	}, nil
}
