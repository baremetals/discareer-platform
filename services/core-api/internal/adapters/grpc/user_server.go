package grpcadapter

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type UserServer struct {
	corev1.UnimplementedUserServiceServer
	repo ports.UserRepository
}

func NewUserServer(repo ports.UserRepository) *UserServer {
	return &UserServer{repo: repo}
}

func toProtoStatus(s string) corev1.SubscriptionStatus {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "FREE":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE
	case "TRIAL":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL
	case "PRO":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO
	case "CANCELLED":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED
	case "EXPIRED":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED
	default:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_UNSPECIFIED
	}
}

func toProtoUser(u *domain.User) *corev1.UserSummary {
	return &corev1.UserSummary{
		Id:                 u.ID,
		FirebaseId:         u.FirebaseID,
		Email:              u.Email,
		FirstName:          u.FirstName,
		LastName:           u.LastName,
		StripeCustomerId:   u.StripeCustomerID,
		SubscriptionStatus: toProtoStatus(u.SubscriptionStatus),
	}
}

func (s *UserServer) GetUserById(ctx context.Context, req *corev1.GetUserByIdRequest) (*corev1.GetUserByIdResponse, error) {
	u, err := s.repo.GetByID(ctx, req.GetUserId())
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, status.Errorf(codes.NotFound, "user %d not found", req.GetUserId())
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to load user: %v", err)
	}
	return &corev1.GetUserByIdResponse{User: toProtoUser(u)}, nil
}

func (s *UserServer) GetUserByFirebaseId(ctx context.Context, req *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
	u, err := s.repo.GetByFirebaseID(ctx, req.GetFirebaseId())
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to load user: %v", err)
	}
	return &corev1.GetUserByFirebaseIdResponse{User: toProtoUser(u)}, nil
}

func (s *UserServer) GetUserByStripeCustomerId(ctx context.Context, req *corev1.GetUserByStripeCustomerIdRequest) (*corev1.GetUserByStripeCustomerIdResponse, error) {
	u, err := s.repo.GetByStripeCustomerID(ctx, req.GetStripeCustomerId())
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to load user: %v", err)
	}
	return &corev1.GetUserByStripeCustomerIdResponse{User: toProtoUser(u)}, nil
}
