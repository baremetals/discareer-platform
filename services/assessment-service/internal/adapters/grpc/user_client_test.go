package grpcadapter

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"discareer.co.uk/assessment-service/internal/domain"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type fakeUserServer struct {
	corev1.UnimplementedUserServiceServer
	fn func(ctx context.Context, req *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error)
}

func (f *fakeUserServer) GetUserByFirebaseId(ctx context.Context, req *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
	return f.fn(ctx, req)
}

func startBufconnUserClient(t *testing.T, fn func(context.Context, *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error)) *UserClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	corev1.RegisterUserServiceServer(srv, &fakeUserServer{fn: fn})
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
		t.Fatalf("grpc.NewClient bufconn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewUserClientFromProto(corev1.NewUserServiceClient(conn))
}

func TestUserClient_BufconnScenarios(t *testing.T) {
	t.Run("OK maps UserRef and enforces deadline", func(t *testing.T) {
		var sawDeadline bool
		client := startBufconnUserClient(t, func(ctx context.Context, req *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
			if d, ok := ctx.Deadline(); ok && time.Until(d) <= defaultCoreRPCTimeout+100*time.Millisecond {
				sawDeadline = true
			}
			return &corev1.GetUserByFirebaseIdResponse{
				User: &corev1.UserSummary{
					Id:         42,
					FirebaseId: req.GetFirebaseId(),
					Email:      "ada@discareer.co.uk",
					FirstName:  "Ada",
					LastName:   "Lovelace",
				},
			}, nil
		})
		u, err := client.GetUserByFirebaseID(context.Background(), "fb_42")
		if err != nil {
			t.Fatalf("GetUserByFirebaseID: %v", err)
		}
		if !sawDeadline {
			t.Fatalf("expected 2s RPC deadline on gRPC context")
		}
		if u.ID != 42 || u.FirebaseID != "fb_42" || u.FirstName != "Ada" {
			t.Fatalf("unexpected user: %+v", u)
		}
	})

	t.Run("NotFound maps to domain.ErrUserNotFound", func(t *testing.T) {
		client := startBufconnUserClient(t, func(_ context.Context, _ *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
			return nil, status.Error(codes.NotFound, "missing")
		})
		_, err := client.GetUserByFirebaseID(context.Background(), "missing")
		if !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("Unavailable maps to domain.ErrUpstreamUnavailable", func(t *testing.T) {
		client := startBufconnUserClient(t, func(_ context.Context, _ *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
			return nil, status.Error(codes.Unavailable, "core-api down")
		})
		_, err := client.GetUserByFirebaseID(context.Background(), "fb_42")
		if !errors.Is(err, domain.ErrUpstreamUnavailable) {
			t.Fatalf("expected ErrUpstreamUnavailable, got %v", err)
		}
	})
}
