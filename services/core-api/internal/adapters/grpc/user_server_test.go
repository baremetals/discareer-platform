package grpcadapter_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	grpcadapter "discareer.co.uk/core-api/internal/adapters/grpc"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/domain"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

func startTestUserServer(t *testing.T, users *memory.UserRepo, profiles *memory.ProfileRepo) corev1.UserServiceClient {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	corev1.RegisterUserServiceServer(srv, grpcadapter.NewUserServer(users, profiles, profiles))
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return corev1.NewUserServiceClient(conn)
}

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
	repo.Seed(domain.User{
		ID:                 22,
		FirebaseID:         "fb_past_due",
		Email:              "pastdue@discareer.co.uk",
		FirstName:          "Ada",
		LastName:           "Lovelace",
		Status:             domain.UserStatusActive,
		SubscriptionStatus: "past_due",
	})

	client := startTestUserServer(t, repo, memory.NewProfileRepo(repo))
	tests := []struct {
		uid  string
		want corev1.SubscriptionStatus
	}{
		{uid: "fb_uid_1", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO},
		{uid: "fb_trial", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_TRIAL},
		{uid: "fb_free", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE},
		{uid: "fb_past_due", want: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE},
	}

	for _, tc := range tests {
		t.Run(tc.uid, func(t *testing.T) {
			resp, err := client.GetUserByFirebaseId(context.Background(), &corev1.GetUserByFirebaseIdRequest{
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

func TestUserServer_UpdateUserBilling(t *testing.T) {
	repo := memory.NewUserRepo()
	client := startTestUserServer(t, repo, memory.NewProfileRepo(repo))

	// Partial update: stripe customer ID only
	resp, err := client.UpdateUserBilling(context.Background(), &corev1.UpdateUserBillingRequest{
		UserId:           1,
		StripeCustomerId: "cus_updated_123",
	})
	if err != nil {
		t.Fatalf("UpdateUserBilling stripe_customer_id: %v", err)
	}
	if resp.GetUser().GetStripeCustomerId() != "cus_updated_123" {
		t.Fatalf("got stripe_customer_id %q, want cus_updated_123", resp.GetUser().GetStripeCustomerId())
	}
	if resp.GetUser().GetSubscriptionStatus() != corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PRO {
		t.Fatalf("expected status unchanged PRO, got %v", resp.GetUser().GetSubscriptionStatus())
	}

	// Partial update: PAST_DUE status only
	resp, err = client.UpdateUserBilling(context.Background(), &corev1.UpdateUserBillingRequest{
		UserId:             1,
		SubscriptionStatus: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE,
	})
	if err != nil {
		t.Fatalf("UpdateUserBilling past_due: %v", err)
	}
	if resp.GetUser().GetSubscriptionStatus() != corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_PAST_DUE {
		t.Fatalf("got status %v, want PAST_DUE", resp.GetUser().GetSubscriptionStatus())
	}
	if resp.GetUser().GetStripeCustomerId() != "cus_updated_123" {
		t.Fatalf("expected stripe_customer_id preserved, got %q", resp.GetUser().GetStripeCustomerId())
	}

	// Validation error: neither field set
	if _, err := client.UpdateUserBilling(context.Background(), &corev1.UpdateUserBillingRequest{UserId: 1}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}

	// NotFound for unknown user
	if _, err := client.UpdateUserBilling(context.Background(), &corev1.UpdateUserBillingRequest{
		UserId:             9999,
		SubscriptionStatus: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE,
	}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}
}

func TestUserServer_GetUserFeatureUsage(t *testing.T) {
	users := memory.NewUserRepo()
	profiles := memory.NewProfileRepo(users)
	client := startTestUserServer(t, users, profiles)

	// User with no profile row yet returns {0, 0}, NOT NotFound (Appraisal Finding #7)
	resp, err := client.GetUserFeatureUsage(context.Background(), &corev1.GetUserFeatureUsageRequest{UserId: 999})
	if err != nil {
		t.Fatalf("GetUserFeatureUsage(no profile): %v", err)
	}
	if resp.GetCvVersionCount() != 0 || resp.GetProfileCount() != 0 {
		t.Fatalf("got (%d, %d), want (0, 0)", resp.GetCvVersionCount(), resp.GetProfileCount())
	}

	// Seed profile + 2 CVs for fresh user 50
	fn := "Grace"
	if _, err := profiles.Create(context.Background(), 50, &domain.UserProfile{FullName: &fn, Email: "grace@discareer.co.uk"}, "grace", 1735516800); err != nil {
		t.Fatalf("Create profile: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := profiles.CreateFromMaster(context.Background(), 50, "CV", "grace@discareer.co.uk", "share", "grace", 1735516800); err != nil {
			t.Fatalf("CreateFromMaster: %v", err)
		}
	}

	resp, err = client.GetUserFeatureUsage(context.Background(), &corev1.GetUserFeatureUsageRequest{UserId: 50})
	if err != nil {
		t.Fatalf("GetUserFeatureUsage(user 1): %v", err)
	}
	if resp.GetProfileCount() != 1 || resp.GetCvVersionCount() != 2 {
		t.Fatalf("got (profile=%d, cv=%d), want (1, 2)", resp.GetProfileCount(), resp.GetCvVersionCount())
	}

	// Validation error
	if _, err := client.GetUserFeatureUsage(context.Background(), &corev1.GetUserFeatureUsageRequest{UserId: 0}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}
}
