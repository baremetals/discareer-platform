package grpcadapter_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	grpcadapter "discareer.co.uk/content-service/internal/adapters/grpc"
	"discareer.co.uk/content-service/internal/domain"
	corev1 "discareer.co.uk/proto/discareer/core/v1"
)

type stubUserServer struct {
	corev1.UnimplementedUserServiceServer
}

func (s *stubUserServer) GetUserByFirebaseId(_ context.Context, req *corev1.GetUserByFirebaseIdRequest) (*corev1.GetUserByFirebaseIdResponse, error) {
	switch req.GetFirebaseId() {
	case "fb-1":
		return &corev1.GetUserByFirebaseIdResponse{
			User: &corev1.UserSummary{Id: 101, FirebaseId: "fb-1", Email: "a@discareer.co.uk", FirstName: "Ada", LastName: "Lovelace"},
		}, nil
	case "missing":
		return nil, status.Error(codes.NotFound, "user not found")
	default:
		return nil, status.Error(codes.Unavailable, "core-api unavailable")
	}
}

func TestUserClient_BufconnResolutionAndErrorMapping(t *testing.T) {
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	corev1.RegisterUserServiceServer(srv, &stubUserServer{})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}
	defer conn.Close()

	client := grpcadapter.NewUserClientFromProto(corev1.NewUserServiceClient(conn))

	u, err := client.GetUserByFirebaseID(context.Background(), "fb-1")
	if err != nil || u.ID != 101 || u.Email != "a@discareer.co.uk" {
		t.Fatalf("unexpected user: %+v err=%v", u, err)
	}
	if _, err := client.GetUserByFirebaseID(context.Background(), "missing"); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
	if _, err := client.GetUserByFirebaseID(context.Background(), "boom"); !errors.Is(err, domain.ErrUpstreamUnavailable) {
		t.Fatalf("expected ErrUpstreamUnavailable, got %v", err)
	}
}
