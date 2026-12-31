package entitlement_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"discareer.co.uk/core-api/internal/adapters/entitlement"
	"discareer.co.uk/core-api/internal/adapters/memory"
	"discareer.co.uk/core-api/internal/domain"
	billingv1 "discareer.co.uk/proto/discareer/billing/v1"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type stubBillingServer struct {
	billingv1.UnimplementedBillingServiceServer
	mu      sync.Mutex
	lastReq *billingv1.CheckEntitlementRequest
	resp    *billingv1.CheckEntitlementResponse
	err     error
}

func (s *stubBillingServer) CheckEntitlement(_ context.Context, req *billingv1.CheckEntitlementRequest) (*billingv1.CheckEntitlementResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastReq = req
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

func startStubBilling(t *testing.T, stub *stubBillingServer) billingv1.BillingServiceClient {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	billingv1.RegisterBillingServiceServer(srv, stub)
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
	return billingv1.NewBillingServiceClient(conn)
}

func TestBillingGRPCChecker_PassesCurrentStatusAndEnforcesDecisions(t *testing.T) {
	users := memory.NewUserRepo()
	profiles := memory.NewProfileRepo(users)
	fn := "Grace"
	if _, err := profiles.Create(context.Background(), 50, &domain.UserProfile{FullName: &fn, Email: "g@discareer.co.uk"}, "g", 1735516800); err != nil {
		t.Fatalf("Create profile: %v", err)
	}
	if _, err := profiles.CreateFromMaster(context.Background(), 50, "CV 1", "g@discareer.co.uk", "s1", "g", 1735516800); err != nil {
		t.Fatalf("CreateFromMaster: %v", err)
	}

	stub := &stubBillingServer{
		resp: &billingv1.CheckEntitlementResponse{Allowed: true, EffectiveStatus: corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE},
	}
	checker := entitlement.NewBillingGRPCCheckerFromClient(startStubBilling(t, stub), profiles)

	user := &domain.User{ID: 50, FirebaseID: "fb_50", SubscriptionStatus: "free"}
	if err := checker.Check(context.Background(), user, domain.FeatureCVVersions); err != nil {
		t.Fatalf("expected allowed, got %v", err)
	}
	if stub.lastReq.GetCurrentStatus() != corev1.SubscriptionStatus_SUBSCRIPTION_STATUS_FREE {
		t.Fatalf("expected current_status FREE passed to avoid ping-pong, got %v", stub.lastReq.GetCurrentStatus())
	}
	if stub.lastReq.GetCurrentUsage() != 1 {
		t.Fatalf("expected current_usage=1, got %d", stub.lastReq.GetCurrentUsage())
	}

	// Denied returns EntitlementError
	stub.mu.Lock()
	stub.resp = &billingv1.CheckEntitlementResponse{
		Allowed:      false,
		DenialReason: billingv1.EntitlementDenialReason_ENTITLEMENT_DENIAL_REASON_PRO_REQUIRED,
		Message:      "'cv_ai_rewrite' requires a Pro subscription. Please upgrade your plan.",
	}
	stub.mu.Unlock()

	err := checker.Check(context.Background(), user, domain.FeatureCVAIRewrite)
	var entErr *domain.EntitlementError
	if !errors.As(err, &entErr) {
		t.Fatalf("expected *EntitlementError, got %v", err)
	}
	if !errors.Is(err, domain.ErrEntitlementDenied) {
		t.Fatalf("expected unwrap to ErrEntitlementDenied")
	}

	// Fail-closed when billing-service is unavailable
	stub.mu.Lock()
	stub.err = status.Error(codes.Unavailable, "billing down")
	stub.mu.Unlock()

	err = checker.Check(context.Background(), user, domain.FeatureCVAIRewrite)
	if !errors.Is(err, domain.ErrUpstreamBilling) {
		t.Fatalf("expected ErrUpstreamBilling on upstream failure, got %v", err)
	}
}
