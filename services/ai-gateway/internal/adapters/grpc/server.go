package grpcadapter

import (
	"context"
	"errors"
	"io"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

const (
	ErrorDomain         = "discareer.ai.v1"
	MaxRecvMsgSizeBytes = 16 * 1024 * 1024 // 16 MB for inline multimodal attachments
	MaxStreamDeadline   = 90 * time.Second
)

type Server struct {
	aiv1.UnimplementedAIGatewayServiceServer
	inference *application.InferenceService
	stream    *application.StreamService
}

func NewServer(inference *application.InferenceService, stream ...*application.StreamService) *Server {
	var st *application.StreamService
	if len(stream) > 0 {
		st = stream[0]
	}
	return &Server{inference: inference, stream: st}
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

func (s *Server) StreamChat(stream grpc.BidiStreamingServer[aiv1.StreamChatRequest, aiv1.StreamChatResponse]) error {
	if s.stream == nil {
		return status.Error(codes.Unimplemented, "StreamChat not configured")
	}

	streamCtx, cancel := withMaxDeadline(stream.Context(), MaxStreamDeadline)
	defer cancel()

	firstMsg, err := stream.Recv()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return toGRPCError(domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "stream closed before ChatStart"))
		}
		return err
	}
	start := firstMsg.GetStart()
	if start == nil {
		return toGRPCError(domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "first StreamChatRequest must contain start"))
	}

	// Single background reader feeds subsequent ToolResultBatch messages so awaitTools
	// can select cleanly against waitCtx.Done() without leaking goroutines.
	type recvResult struct {
		msg *aiv1.StreamChatRequest
		err error
	}
	recvCh := make(chan recvResult, 1)
	go func() {
		defer close(recvCh)
		for {
			msg, rerr := stream.Recv()
			select {
			case recvCh <- recvResult{msg: msg, err: rerr}:
				if rerr != nil {
					return
				}
			case <-streamCtx.Done():
				return
			}
		}
	}()

	startReq := domain.ChatStartRequest{
		Meta:              fromProtoMeta(start.GetMeta()),
		Tier:              fromProtoTier(start.GetTier()),
		SystemInstruction: start.GetSystemInstruction(),
		History:           fromProtoHistory(start.GetHistory()),
		UserMessage:       start.GetUserMessage(),
		Tools:             fromProtoTools(start.GetTools()),
		Temperature:       start.Temperature,
		MaxOutputTokens:   start.MaxOutputTokens,
		MaxToolIterations: int(start.GetMaxToolIterations()),
	}

	emit := func(ev domain.StreamEvent) error {
		return stream.Send(toProtoStreamEvent(ev))
	}

	awaitTools := func(waitCtx context.Context, _ []domain.ToolCall) ([]domain.ToolCallResult, error) {
		select {
		case <-waitCtx.Done():
			return nil, waitCtx.Err()
		case res, ok := <-recvCh:
			if !ok {
				return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "client closed stream while awaiting tool results")
			}
			if res.err != nil {
				if errors.Is(res.err, io.EOF) {
					return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "client EOF while awaiting tool results")
				}
				return nil, res.err
			}
			batch := res.msg.GetToolResultBatch()
			if batch == nil {
				return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", "expected tool_result_batch message")
			}
			out := make([]domain.ToolCallResult, 0, len(batch.GetResults()))
			for _, tr := range batch.GetResults() {
				out = append(out, domain.ToolCallResult{
					CallID:     tr.GetCallId(),
					ToolName:   tr.GetToolName(),
					ResultJSON: tr.GetResultJson(),
					IsError:    tr.GetIsError(),
				})
			}
			return out, nil
		}
	}

	if err := s.stream.RunStream(streamCtx, startReq, emit, awaitTools); err != nil {
		return toGRPCError(err)
	}
	return nil
}

func withMaxDeadline(ctx context.Context, maxDur time.Duration) (context.Context, context.CancelFunc) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= maxDur {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, maxDur)
}

func fromProtoHistory(msgs []*aiv1.ChatMessage) []domain.ChatTurn {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]domain.ChatTurn, 0, len(msgs))
	for _, m := range msgs {
		if m == nil {
			continue
		}
		role := domain.ChatRoleModel
		if m.GetRole() == aiv1.ChatRole_CHAT_ROLE_USER {
			role = domain.ChatRoleUser
		}
		out = append(out, domain.ChatTurn{Role: role, Content: m.GetContent()})
	}
	return out
}

func fromProtoTools(tools []*aiv1.ToolDeclaration) []domain.ToolDeclaration {
	if len(tools) == 0 {
		return nil
	}
	out := make([]domain.ToolDeclaration, 0, len(tools))
	for _, td := range tools {
		if td == nil {
			continue
		}
		out = append(out, domain.ToolDeclaration{
			Name:                 td.GetName(),
			Description:          td.GetDescription(),
			ParametersJSONSchema: td.GetParametersJsonSchema(),
		})
	}
	return out
}

func toProtoStreamEvent(ev domain.StreamEvent) *aiv1.StreamChatResponse {
	switch ev.Kind {
	case domain.StreamEventStatus:
		return &aiv1.StreamChatResponse{
			Event: &aiv1.StreamChatResponse_Status{
				Status: &aiv1.StatusEvent{Stage: ev.Stage, ToolNames: ev.ToolNames},
			},
		}
	case domain.StreamEventDelta:
		return &aiv1.StreamChatResponse{
			Event: &aiv1.StreamChatResponse_Delta{
				Delta: &aiv1.TextDelta{Text: ev.TextDelta},
			},
		}
	case domain.StreamEventToolCallBatch:
		calls := make([]*aiv1.ToolCallRequest, 0, len(ev.ToolCalls))
		for _, c := range ev.ToolCalls {
			calls = append(calls, &aiv1.ToolCallRequest{
				CallId:        c.ID,
				ToolName:      c.Name,
				ArgumentsJson: c.ArgumentsJSON,
			})
		}
		return &aiv1.StreamChatResponse{
			Event: &aiv1.StreamChatResponse_ToolCallBatch{
				ToolCallBatch: &aiv1.ToolCallBatch{Calls: calls},
			},
		}
	default:
		done := ev.Done
		if done == nil {
			done = &domain.StreamDoneResult{}
		}
		return &aiv1.StreamChatResponse{
			Event: &aiv1.StreamChatResponse_Done{
				Done: &aiv1.DoneEvent{
					FullText:      done.FullText,
					Usage:         toProtoUsage(done.Usage),
					ModelUsed:     done.ModelUsed,
					FinishReason:  done.FinishReason,
					ExecutedTools: done.ExecutedTools,
					UsedFallback:  done.UsedFallback,
				},
			},
		}
	}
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
