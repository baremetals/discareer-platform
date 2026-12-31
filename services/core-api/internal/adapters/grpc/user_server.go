package grpcadapter

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type UserServer struct {
	corev1.UnimplementedUserServiceServer
	repo     ports.UserRepository
	profiles ports.ProfileRepository
	cvs      ports.CVVersionRepository
}

func NewUserServer(repo ports.UserRepository, profiles ports.ProfileRepository, cvs ports.CVVersionRepository) *UserServer {
	return &UserServer{
		repo:     repo,
		profiles: profiles,
		cvs:      cvs,
	}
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
	case "PAST_DUE":
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE
	default:
		return corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_UNSPECIFIED
	}
}

func fromProtoStatus(s corev1.SubscriptionStatus) (string, bool) {
	switch s {
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_UNSPECIFIED:
		return "", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE:
		return "free", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL:
		return "trial", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO:
		return "pro", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_CANCELLED:
		return "cancelled", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_EXPIRED:
		return "expired", true
	case corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE:
		return "past_due", true
	default:
		return "", false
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

func (s *UserServer) UpdateUserBilling(ctx context.Context, req *corev1.UpdateUserBillingRequest) (*corev1.UpdateUserBillingResponse, error) {
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "user_id must be positive")
	}
	statusStr, valid := fromProtoStatus(req.GetSubscriptionStatus())
	if !valid {
		return nil, status.Error(codes.InvalidArgument, "invalid subscription_status")
	}
	stripeID := strings.TrimSpace(req.GetStripeCustomerId())
	if statusStr == "" && stripeID == "" {
		return nil, status.Error(codes.InvalidArgument, "at least one of subscription_status or stripe_customer_id is required")
	}

	u, err := s.repo.UpdateBilling(ctx, req.GetUserId(), statusStr, stripeID, "billing-service", time.Now().UTC().Unix())
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, status.Errorf(codes.NotFound, "user %d not found", req.GetUserId())
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to update user billing: %v", err)
	}
	return &corev1.UpdateUserBillingResponse{User: toProtoUser(u)}, nil
}

func (s *UserServer) GetUserFeatureUsage(ctx context.Context, req *corev1.GetUserFeatureUsageRequest) (*corev1.GetUserFeatureUsageResponse, error) {
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "user_id must be positive")
	}

	var cvCount int32
	if s.cvs != nil {
		c, err := s.cvs.CountByUserID(ctx, req.GetUserId())
		if err != nil {
			return nil, status.Errorf(codes.Internal, "failed to count cv versions: %v", err)
		}
		cvCount = int32(c)
	}

	var profileCount int32
	if s.profiles != nil {
		_, err := s.profiles.GetByUserID(ctx, req.GetUserId())
		if err == nil {
			profileCount = 1
		} else if !errors.Is(err, domain.ErrProfileNotFound) {
			return nil, status.Errorf(codes.Internal, "failed to check master profile: %v", err)
		}
	}

	return &corev1.GetUserFeatureUsageResponse{
		CvVersionCount: cvCount,
		ProfileCount:   profileCount,
	}, nil
}
