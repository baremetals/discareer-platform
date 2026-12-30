package grpcadapter

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"discareer.co.uk/ai-gateway/internal/adapters/memory"
	schemaadapter "discareer.co.uk/ai-gateway/internal/adapters/schema"
	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

func startBufconnServer(t *testing.T, svc *application.InferenceService) (aiv1.AIGatewayServiceClient, func()) {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer(grpc.MaxRecvMsgSize(MaxRecvMsgSizeBytes))
	aiv1.RegisterAIGatewayServiceServer(srv, NewServer(svc))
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
	return aiv1.NewAIGatewayServiceClient(conn), func() {
		_ = conn.Close()
		srv.Stop()
		_ = lis.Close()
	}
}

func errorInfoReason(t *testing.T, err error) (codes.Code, string) {
	t.Helper()
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected grpc status error, got %v", err)
	}
	for _, d := range st.Details() {
		if ei, ok := d.(*errdetails.ErrorInfo); ok && ei.Domain == ErrorDomain {
			return st.Code(), ei.Reason
		}
	}
	t.Fatalf("expected ErrorInfo detail on %v", err)
	return st.Code(), ""
}

func TestGRPCServer_AllErrorCodesAndErrorInfoReasons(t *testing.T) {
	models := domain.ModelRouterConfig{
		domain.ModelTierBalanced: {PrimaryModel: "gemini-2.5-flash", FallbackModel: "gemini-2.5-flash-lite"},
	}

	cases := []struct {
		name         string
		providerErr  error
		providerText string
		breakerOpen  bool
		rateLimited  bool
		badRequest   bool
		wantCode     codes.Code
		wantReason   string
	}{
		{name: "invalid input", badRequest: true, wantCode: codes.InvalidArgument, wantReason: "INVALID_INPUT"},
		{name: "safety blocked", providerErr: domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", "safety"), wantCode: codes.FailedPrecondition, wantReason: "SAFETY_BLOCKED"},
		{name: "rate limited", rateLimited: true, wantCode: codes.ResourceExhausted, wantReason: "RATE_LIMITED"},
		{name: "circuit open", breakerOpen: true, wantCode: codes.Unavailable, wantReason: "CIRCUIT_OPEN"},
		{name: "provider unavailable", providerErr: domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "503"), wantCode: codes.Unavailable, wantReason: "PROVIDER_UNAVAILABLE"},
		{name: "timeout", providerErr: domain.NewError(domain.ErrTimeout, "TIMEOUT", "deadline"), wantCode: codes.DeadlineExceeded, wantReason: "TIMEOUT"},
		{name: "schema violation", providerText: `{"missing_required":true}`, wantCode: codes.Internal, wantReason: "SCHEMA_VIOLATION"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &memory.FakeLLMProvider{
				Handler: func(_ int, _ domain.ProviderRequest) (*domain.ProviderResponse, error) {
					if tc.providerErr != nil {
						return nil, tc.providerErr
					}
					return &domain.ProviderResponse{Text: tc.providerText, FinishReason: "STOP"}, nil
				},
			}
			limiter := &memory.FakeRateLimiter{
				AllowFn: func(_ domain.Priority) (bool, error) { return !tc.rateLimited, nil },
			}
			breaker := memory.NewFakeCircuitBreaker()
			if tc.breakerOpen {
				breaker.OpenModel["gemini-2.5-flash"] = true
				breaker.OpenModel["gemini-2.5-flash-lite"] = true
			}
			svc := application.NewInferenceService(provider, schemaadapter.NewValidator(16), limiter, breaker, &memory.FakeMetricsRecorder{}, application.InferenceConfig{
				Models:     models,
				MaxRetries: 1,
				SleepFunc:  func(_ context.Context, _ time.Duration) error { return nil },
			})

			client, cleanup := startBufconnServer(t, svc)
			defer cleanup()

			meta := &aiv1.CallerMetadata{
				CallerService: "profile-service",
				TaskName:      "test_task",
				UserId:        "u1",
				Priority:      aiv1.Priority_PRIORITY_INTERACTIVE,
			}

			var err error
			if tc.badRequest {
				_, err = client.GenerateText(context.Background(), &aiv1.GenerateTextRequest{Meta: meta})
			} else if tc.providerText != "" {
				_, err = client.GenerateStructured(context.Background(), &aiv1.GenerateStructuredRequest{
					Meta:       meta,
					Tier:       aiv1.ModelTier_MODEL_TIER_BALANCED,
					UserPrompt: "parse",
					JsonSchema: `{"type":"object","required":["full_name"],"properties":{"full_name":{"type":"string"}}}`,
				})
			} else {
				_, err = client.GenerateText(context.Background(), &aiv1.GenerateTextRequest{
					Meta:       meta,
					Tier:       aiv1.ModelTier_MODEL_TIER_BALANCED,
					UserPrompt: "hello",
				})
			}

			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			gotCode, gotReason := errorInfoReason(t, err)
			if gotCode != tc.wantCode || gotReason != tc.wantReason {
				t.Fatalf("got (%v, %q), want (%v, %q)", gotCode, gotReason, tc.wantCode, tc.wantReason)
			}
		})
	}
}

func TestGRPCServer_StreamChatBidiToolCallBatch(t *testing.T) {
	models := domain.ModelRouterConfig{
		domain.ModelTierBalanced: {PrimaryModel: "gemini-3.5-flash", FallbackModel: "gemini-3.5-flash-lite"},
	}
	streamProv := &memory.FakeStreamingLLMProvider{
		Handler: func(idx int, _ domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
			if idx == 0 {
				return onChunk(domain.StreamChunk{
					ModelPart: &domain.ModelPart{
						ThoughtSignature: []byte("sig-1"),
						FunctionCall:     &domain.ToolCall{ID: "call-1", Name: "check_uk_sponsor", ArgumentsJSON: `{"company_name":"Monzo"}`},
					},
				})
			}
			if err := onChunk(domain.StreamChunk{TextDelta: "Monzo sponsors visas."}); err != nil {
				return err
			}
			return onChunk(domain.StreamChunk{FinishReason: "STOP", Usage: &domain.UsageMetadata{TotalTokens: 42}})
		},
	}

	inf := application.NewInferenceService(&memory.FakeLLMProvider{}, schemaadapter.NewValidator(16), &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, application.InferenceConfig{Models: models})
	stSvc := application.NewStreamService(streamProv, schemaadapter.NewValidator(16), &memory.FakeRateLimiter{}, memory.NewFakeCircuitBreaker(), &memory.FakeMetricsRecorder{}, application.StreamConfig{Models: models})

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer(grpc.MaxRecvMsgSize(MaxRecvMsgSizeBytes))
	aiv1.RegisterAIGatewayServiceServer(srv, NewServer(inf, stSvc))
	go func() { _ = srv.Serve(lis) }()
	defer func() { srv.Stop(); _ = lis.Close() }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	client := aiv1.NewAIGatewayServiceClient(conn)
	stream, err := client.StreamChat(context.Background())
	if err != nil {
		t.Fatalf("StreamChat open failed: %v", err)
	}

	if err := stream.Send(&aiv1.StreamChatRequest{
		Payload: &aiv1.StreamChatRequest_Start{
			Start: &aiv1.ChatStart{
				Meta:        &aiv1.CallerMetadata{CallerService: "chat-service", TaskName: "job_consult", UserId: "u1", Priority: aiv1.Priority_PRIORITY_INTERACTIVE},
				Tier:        aiv1.ModelTier_MODEL_TIER_BALANCED,
				UserMessage: "Does Monzo sponsor?",
				Tools:       []*aiv1.ToolDeclaration{{Name: "check_uk_sponsor", Description: "Check sponsor"}},
			},
		},
	}); err != nil {
		t.Fatalf("send ChatStart failed: %v", err)
	}

	var gotFullText string
	for {
		ev, err := stream.Recv()
		if err != nil {
			t.Fatalf("stream recv failed: %v", err)
		}
		if batch := ev.GetToolCallBatch(); batch != nil {
			if len(batch.GetCalls()) != 1 || batch.GetCalls()[0].GetToolName() != "check_uk_sponsor" {
				t.Fatalf("unexpected tool batch: %+v", batch)
			}
			if err := stream.Send(&aiv1.StreamChatRequest{
				Payload: &aiv1.StreamChatRequest_ToolResultBatch{
					ToolResultBatch: &aiv1.ToolResultBatch{
						Results: []*aiv1.ToolCallResult{{
							CallId:     batch.GetCalls()[0].GetCallId(),
							ToolName:   "check_uk_sponsor",
							ResultJson: `{"is_licensed":true}`,
						}},
					},
				},
			}); err != nil {
				t.Fatalf("send tool result batch failed: %v", err)
			}
		}
		if done := ev.GetDone(); done != nil {
			gotFullText = done.GetFullText()
			break
		}
	}
	if gotFullText != "Monzo sponsors visas." {
		t.Fatalf("expected final text, got %q", gotFullText)
	}
}
