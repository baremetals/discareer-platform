package aiclient

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

type fakeGatewayServer struct {
	aiv1.UnimplementedAIGatewayServiceServer
	textFn       func(context.Context, *aiv1.GenerateTextRequest) (*aiv1.GenerateTextResponse, error)
	structuredFn func(context.Context, *aiv1.GenerateStructuredRequest) (*aiv1.GenerateStructuredResponse, error)
}

func (f *fakeGatewayServer) GenerateText(ctx context.Context, req *aiv1.GenerateTextRequest) (*aiv1.GenerateTextResponse, error) {
	return f.textFn(ctx, req)
}

func (f *fakeGatewayServer) GenerateStructured(ctx context.Context, req *aiv1.GenerateStructuredRequest) (*aiv1.GenerateStructuredResponse, error) {
	return f.structuredFn(ctx, req)
}

func dialFakeGateway(t *testing.T, srvImpl aiv1.AIGatewayServiceServer) (*Client, func()) {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	aiv1.RegisterAIGatewayServiceServer(srv, srvImpl)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}
	return NewWithConn(conn), func() {
		_ = conn.Close()
		srv.Stop()
		_ = lis.Close()
	}
}

func detailedErr(code codes.Code, reason string) error {
	st := status.New(code, "gateway error")
	d, _ := st.WithDetails(&errdetails.ErrorInfo{Domain: errorDomain, Reason: reason})
	return d.Err()
}

func TestAIClient_GenerateTextAndStructuredGenericDecode(t *testing.T) {
	type parsedJob struct {
		CompanyName string `json:"company_name"`
		JobTitle    string `json:"job_title"`
	}

	fake := &fakeGatewayServer{
		textFn: func(_ context.Context, req *aiv1.GenerateTextRequest) (*aiv1.GenerateTextResponse, error) {
			return &aiv1.GenerateTextResponse{
				Text:         "Rewritten: " + req.GetUserPrompt(),
				ModelUsed:    "gemini-2.5-flash",
				FinishReason: "STOP",
				Usage:        &aiv1.UsageMetadata{InputTokens: 10, OutputTokens: 5, TotalTokens: 15, LatencyMs: 120},
			}, nil
		},
		structuredFn: func(_ context.Context, _ *aiv1.GenerateStructuredRequest) (*aiv1.GenerateStructuredResponse, error) {
			return &aiv1.GenerateStructuredResponse{
				JsonPayload:  `{"company_name":"Monzo","job_title":"Backend Engineer"}`,
				ModelUsed:    "gemini-2.5-flash",
				FinishReason: "STOP",
				Repaired:     true,
				Usage:        &aiv1.UsageMetadata{InputTokens: 50, OutputTokens: 20, TotalTokens: 70, LatencyMs: 300},
			}, nil
		},
	}

	client, cleanup := dialFakeGateway(t, fake)
	defer cleanup()

	meta := CallerMeta{
		CallerService: "jobs-service",
		TaskName:      "parse_jd",
		UserID:        "u-1",
		Priority:      PriorityInteractive,
	}

	textRes, err := client.GenerateText(context.Background(), TextRequest{
		Meta:       meta,
		Tier:       TierBalanced,
		UserPrompt: "hello",
	})
	if err != nil {
		t.Fatalf("GenerateText failed: %v", err)
	}
	if textRes.Text != "Rewritten: hello" || textRes.Usage.TotalTokens != 15 {
		t.Fatalf("unexpected text result: %+v", textRes)
	}

	structRes, err := GenerateStructured[parsedJob](context.Background(), client, StructuredRequest{
		Meta:       meta,
		Tier:       TierBalanced,
		UserPrompt: "Parse JD",
		JSONSchema: `{"type":"object"}`,
	})
	if err != nil {
		t.Fatalf("GenerateStructured failed: %v", err)
	}
	if structRes.Data.CompanyName != "Monzo" || structRes.Data.JobTitle != "Backend Engineer" || !structRes.Repaired {
		t.Fatalf("unexpected structured result: %+v", structRes)
	}
}

func TestAIClient_DecodesStructuredErrorInfoReasons(t *testing.T) {
	cases := []struct {
		code   codes.Code
		reason string
		want   error
	}{
		{codes.InvalidArgument, "INVALID_INPUT", ErrInvalidInput},
		{codes.FailedPrecondition, "SAFETY_BLOCKED", ErrSafetyBlocked},
		{codes.ResourceExhausted, "RATE_LIMITED", ErrRateLimited},
		{codes.Unavailable, "CIRCUIT_OPEN", ErrCircuitOpen},
		{codes.Unavailable, "PROVIDER_UNAVAILABLE", ErrProviderUnavailable},
		{codes.DeadlineExceeded, "TIMEOUT", ErrTimeout},
		{codes.Internal, "SCHEMA_VIOLATION", ErrSchemaViolation},
	}

	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			fake := &fakeGatewayServer{
				textFn: func(_ context.Context, _ *aiv1.GenerateTextRequest) (*aiv1.GenerateTextResponse, error) {
					return nil, detailedErr(tc.code, tc.reason)
				},
			}
			client, cleanup := dialFakeGateway(t, fake)
			defer cleanup()

			_, err := client.GenerateText(context.Background(), TextRequest{
				Meta:       CallerMeta{CallerService: "test", TaskName: "t", Priority: PriorityInteractive},
				Tier:       TierFast,
				UserPrompt: "hi",
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestAIClient_ClampsExcessiveCallerDeadlineToMaxUnaryTimeout(t *testing.T) {
	c := &Client{unaryTimeout: DefaultUnaryTimeout}

	// Tight caller deadline (< 45s) is preserved.
	tightCtx, tightCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer tightCancel()
	gotTight, cancel1 := c.withUnaryDeadline(tightCtx)
	defer cancel1()
	dl1, _ := gotTight.Deadline()
	if time.Until(dl1) > 6*time.Second {
		t.Fatalf("expected tight deadline preserved, got %v", time.Until(dl1))
	}

	// Excessive caller deadline (5m) is clamped to MaxUnaryTimeout (45s).
	longCtx, longCancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer longCancel()
	gotClamped, cancel2 := c.withUnaryDeadline(longCtx)
	defer cancel2()
	dl2, _ := gotClamped.Deadline()
	if time.Until(dl2) > MaxUnaryTimeout+time.Second {
		t.Fatalf("expected clamped deadline <= %v, got %v", MaxUnaryTimeout, time.Until(dl2))
	}
}
