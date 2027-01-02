package grpcadapter

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"discareer.co.uk/assessment-service/internal/domain"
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
	if c != nil && c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *UserClient) GetUserByFirebaseID(ctx context.Context, firebaseID string) (*domain.UserRef, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, defaultCoreRPCTimeout)
	defer cancel()

	resp, err := c.client.GetUserByFirebaseId(rpcCtx, &corev1.GetUserByFirebaseIdRequest{
		FirebaseId: firebaseID,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, domain.ErrUserNotFound
		}
		return nil, fmt.Errorf("%w: core-api GetUserByFirebaseId: %v", domain.ErrUpstreamUnavailable, err)
	}
	u := resp.GetUser()
	if u == nil {
		return nil, domain.ErrUserNotFound
	}
	return &domain.UserRef{
		ID:         u.GetId(),
		FirebaseID: u.GetFirebaseId(),
		Email:      u.GetEmail(),
		FirstName:  u.GetFirstName(),
		LastName:   u.GetLastName(),
	}, nil
}
