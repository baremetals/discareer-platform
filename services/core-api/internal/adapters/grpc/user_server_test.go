package grpcadapter_test

import (
	"context"
	"testing"

	grpcadapter "discareer.co.uk/core-api/internal/adapters/grpc"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/domain"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

func TestUserServer_MapsLowercaseDomainSubscriptionStatusToProtoEnum(t *testing.T) {
	repo := memory.NewUserRepo()
	repo.Seed(domain.User{
		ID:                 20,
		FirebaseID:         "fb_trial",
		Email:              "trial@discareer.co.uk",
		FirstName:          "Grace",
		LastName:           "Hopper",
		Status:             domain.UserStatusActive,
		SubscriptionStatus: "trial",
	})
	repo.Seed(domain.User{
		ID:                 21,
		FirebaseID:         "fb_free",
		Email:              "free@discareer.co.uk",
		FirstName:          "Alan",
		LastName:           "Turing",
		Status:             domain.UserStatusActive,
		SubscriptionStatus: "free",
	})

	srv := grpcadapter.NewUserServer(repo)
	tests := []struct {
		uid  string
		want corev1.SubscriptionStatus
	}{
		{uid: "fb_uid_1", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO},
		{uid: "fb_trial", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL},
		{uid: "fb_free", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE},
	}

	for _, tc := range tests {
		t.Run(tc.uid, func(t *testing.T) {
			resp, err := srv.GetUserByFirebaseId(context.Background(), &corev1.GetUserByFirebaseIdRequest{
				FirebaseId: tc.uid,
			})
			if err != nil {
				t.Fatalf("GetUserByFirebaseId(%q): %v", tc.uid, err)
			}
			if got := resp.GetUser().GetSubscriptionStatus(); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
