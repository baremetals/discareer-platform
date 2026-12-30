package grpcadapter

import (
	"context"
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

const ErrorDomain = "discareer.ai.v1"

const MaxRecvMsgSizeBytes = 16 * 1024 * 1024 // 16 MB for inline multimodal attachments

type Server struct {
	aiv1.UnimplementedAIGatewayServiceServer
	inference *application.InferenceService
}

func NewServer(inference *application.InferenceService) *Server {
	return &Server{inference: inference}
}

func (s *Server) GenerateText(ctx context.Context, req *aiv1.GenerateTextRequest) (*aiv1.GenerateTextResponse, error) {
	if req == nil {
		return nil, toGRPCError(domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "request is nil"))
	}
	res, err := s.inference.GenerateText(ctx, domain.GenerateTextRequest{
		Meta:              fromProtoMeta(req.GetMeta()),
		Tier:              fromProtoTier(req.GetTier()),
		SystemInstruction: req.GetSystemInstruction(),
		UserPrompt:        req.GetUserPrompt(),
		Attachments:       fromProtoAttachments(req.GetAttachments()),
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
	})
	if err != nil {
		return nil, toGRPCError(err)
	}
	return &aiv1.GenerateTextResponse{
		Text:         res.Text,
		Usage:        toProtoUsage(res.Usage),
		ModelUsed:    res.ModelUsed,
		FinishReason: res.FinishReason,
		UsedFallback: res.UsedFallback,
	}, nil
}

func (s *Server) GenerateStructured(ctx context.Context, req *aiv1.GenerateStructuredRequest) (*aiv1.GenerateStructuredResponse, error) {
	if req == nil {
		return nil, toGRPCError(domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "request is nil"))
	}
	res, err := s.inference.GenerateStructured(ctx, domain.GenerateStructuredRequest{
		Meta:              fromProtoMeta(req.GetMeta()),
		Tier:              fromProtoTier(req.GetTier()),
		SystemInstruction: req.GetSystemInstruction(),
		UserPrompt:        req.GetUserPrompt(),
		Attachments:       fromProtoAttachments(req.GetAttachments()),
		JSONSchema:        req.GetJsonSchema(),
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
	})
	if err != nil {
		return nil, toGRPCError(err)
	}
	return &aiv1.GenerateStructuredResponse{
		JsonPayload:  res.JSONPayload,
		Usage:        toProtoUsage(res.Usage),
		ModelUsed:    res.ModelUsed,
		FinishReason: res.FinishReason,
		UsedFallback: res.UsedFallback,
		Repaired:     res.Repaired,
	}, nil
}

func (s *Server) StreamChat(_ grpc.BidiStreamingServer[aiv1.StreamChatRequest, aiv1.StreamChatResponse]) error {
	return status.Error(codes.Unimplemented, "StreamChat is scheduled for 003B")
}

func fromProtoMeta(m *aiv1.CallerMetadata) domain.CallerMetadata {
	if m == nil {
		return domain.CallerMetadata{}
	}
	p := domain.Priority("")
	switch m.GetPriority() {
	case aiv1.Priority_PRIORITY_INTERACTIVE:
		p = domain.PriorityInteractive
	case aiv1.Priority_PRIORITY_BACKGROUND:
		p = domain.PriorityBackground
	}
	return domain.CallerMetadata{
		CallerService: m.GetCallerService(),
		TaskName:      m.GetTaskName(),
		UserID:        m.GetUserId(),
		Priority:      p,
	}
}

func fromProtoTier(t aiv1.ModelTier) domain.ModelTier {
	switch t {
	case aiv1.ModelTier_MODEL_TIER_FAST:
		return domain.ModelTierFast
	case aiv1.ModelTier_MODEL_TIER_BALANCED:
		return domain.ModelTierBalanced
	case aiv1.ModelTier_MODEL_TIER_REASONING:
		return domain.ModelTierReasoning
	default:
		return ""
	}
}

func fromProtoAttachments(atts []*aiv1.Attachment) []domain.Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]domain.Attachment, 0, len(atts))
	for _, a := range atts {
		if a == nil {
			continue
		}
		out = append(out, domain.Attachment{
			Data:     a.GetData(),
			MIMEType: a.GetMimeType(),
		})
	}
	return out
}

func toProtoUsage(u domain.UsageMetadata) *aiv1.UsageMetadata {
	return &aiv1.UsageMetadata{
		InputTokens:  u.InputTokens,
		OutputTokens: u.OutputTokens,
		TotalTokens:  u.TotalTokens,
		LatencyMs:    u.LatencyMs,
	}
}

func toGRPCError(err error) error {
	code := codes.Internal
	reason := "INTERNAL"

	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		code = codes.InvalidArgument
		reason = "INVALID_INPUT"
	case errors.Is(err, domain.ErrSafetyBlocked):
		code = codes.FailedPrecondition
		reason = "SAFETY_BLOCKED"
	case errors.Is(err, domain.ErrRateLimited):
		code = codes.ResourceExhausted
		reason = "RATE_LIMITED"
	case errors.Is(err, domain.ErrCircuitOpen):
		code = codes.Unavailable
		reason = "CIRCUIT_OPEN"
	case errors.Is(err, domain.ErrProviderUnavailable), errors.Is(err, domain.ErrModelNotFound):
		code = codes.Unavailable
		reason = "PROVIDER_UNAVAILABLE"
	case errors.Is(err, domain.ErrTimeout):
		code = codes.DeadlineExceeded
		reason = "TIMEOUT"
	case errors.Is(err, domain.ErrSchemaViolation):
		code = codes.Internal
		reason = "SCHEMA_VIOLATION"
	}

	st := status.New(code, err.Error())
	detailed, detailErr := st.WithDetails(&errdetails.ErrorInfo{
		Domain: ErrorDomain,
		Reason: reason,
	})
	if detailErr != nil {
		return st.Err()
	}
	return detailed.Err()
}
