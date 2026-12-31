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

	grpcadapter "discareer.co.uk/billing-service/internal/adapters/grpc"
	"discareer.co.uk/billing-service/internal/adapters/memory"
	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
	billingv1 "discareer.co.uk/proto/discareer/billing/v1"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

func startTestBillingServer(t *testing.T, svc *application.BillingService) billingv1.BillingServiceClient {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	billingv1.RegisterBillingServiceServer(srv, grpcadapter.NewBillingServer(svc))
	go func() { _ = srv.Serve(lis) }()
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
	return billingv1.NewBillingServiceClient(conn)
}

func TestBillingServer_CheckEntitlement(t *testing.T) {
	subs := memory.NewSubscriptionRepo()
	users := memory.NewUserClientFake()
	users.Seed(domain.UserRef{ID: 1, FirebaseID: "fb_free", SubscriptionStatus: domain.StatusFree})
	svc := application.NewBillingService(subs, users, memory.NewStripeGatewayFake(), nil, "https://discareer.co.uk")
	client := startTestBillingServer(t, svc)

	ctx := context.Background()

	// Fast-path with current_status supplied (zero core-api callback)
	resp, err := client.CheckEntitlement(ctx, &billingv1.CheckEntitlementRequest{
		UserId:        1,
		FirebaseId:    "fb_free",
		FeatureKey:    "cv_ai_rewrite",
		CurrentStatus: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE,
	})
	if err != nil {
		t.Fatalf("CheckEntitlement: %v", err)
	}
	if resp.GetAllowed() || resp.GetDenialReason() != billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_PRO_REQUIRED {
		t.Fatalf("expected PRO_REQUIRED denial, got %+v", resp)
	}
	if users.GetByFirebaseCalls != 0 {
		t.Fatalf("expected 0 GetUserByFirebaseId calls, got %d", users.GetByFirebaseCalls)
	}

	// Limit reached
	resp, err = client.CheckEntitlement(ctx, &billingv1.CheckEntitlementRequest{
		UserId:        1,
		FirebaseId:    "fb_free",
		FeatureKey:    "cv_versions",
		CurrentUsage:  5,
		CurrentStatus: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE,
	})
	if err != nil || resp.GetAllowed() || resp.GetDenialReason() != billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_LIMIT_REACHED || resp.GetLimit() != 5 {
		t.Fatalf("expected LIMIT_REACHED(5), got %+v, err=%v", resp, err)
	}

	// InvalidArgument when feature_key empty
	if _, err := client.CheckEntitlement(ctx, &billingv1.CheckEntitlementRequest{UserId: 1}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}

	// Fallback NotFound when current_status UNSPECIFIED and user missing
	if _, err := client.CheckEntitlement(ctx, &billingv1.CheckEntitlementRequest{FirebaseId: "missing", FeatureKey: "cv_versions"}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}

	// Upstream Unavailable propagates codes.Unavailable
	users.GetErr = domain.ErrUpstreamUnavailable
	if _, err := client.CheckEntitlement(ctx, &billingv1.CheckEntitlementRequest{FirebaseId: "fb_free", FeatureKey: "cv_versions"}); status.Code(err) != codes.Unavailable {
		t.Fatalf("expected Unavailable, got %v", err)
	}
}
