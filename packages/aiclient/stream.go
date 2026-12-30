package aiclient

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

const MaxStreamTimeout = 90 * time.Second

type ChatRole int

const (
	RoleUser ChatRole = iota + 1
	RoleModel
)

type ChatMessage struct {
	Role    ChatRole
	Content string
}

type ToolDeclaration struct {
	Name                 string
	Description          string
	ParametersJSONSchema string
}

type ToolCall struct {
	CallID        string
	ToolName      string
	ArgumentsJSON string
}

type ChatStartRequest struct {
	Meta              CallerMeta
	Tier              ModelTier
	SystemInstruction string
	History           []ChatMessage
	UserMessage       string
	Tools             []ToolDeclaration
	Temperature       *float32
	MaxOutputTokens   *int32
	MaxToolIterations int32
}

type StreamEventKind string

const (
	EventStatus StreamEventKind = "status"
	EventDelta  StreamEventKind = "delta"
	EventDone   StreamEventKind = "done"
	EventError  StreamEventKind = "error"
)

type StreamDoneResult struct {
	FullText      string
	Usage         Usage
	ModelUsed     string
	FinishReason  string
	ExecutedTools []string
	UsedFallback  bool
}

type StreamEvent struct {
	Kind      StreamEventKind
	Stage     string
	ToolNames []string
	TextDelta string
	Done      *StreamDoneResult
	Err       error
}

// ToolExecutorFunc executes a single tool requested by Gemini and returns JSON output + isError flag.
type ToolExecutorFunc func(ctx context.Context, call ToolCall) (resultJSON string, isError bool)

// StreamChat opens a bidirectional stream to ai-gateway, transparently handles parallel ToolCallBatch
// roundtrips using execTool, and delivers high-level status/delta/done/error events on the returned channel.
func (c *Client) StreamChat(ctx context.Context, req ChatStartRequest, execTool ToolExecutorFunc) (<-chan StreamEvent, error) {
	streamCtx, cancel := withMaxStreamDeadline(ctx)
	stream, err := c.rpc.StreamChat(streamCtx)
	if err != nil {
		cancel()
		return nil, decodeGRPCError(err)
	}

	if err := stream.Send(&aiv1.StreamChatRequest{
		Payload: &aiv1.StreamChatRequest_Start{
			Start: &aiv1.ChatStart{
				Meta:              toProtoMeta(req.Meta),
				Tier:              toProtoTier(req.Tier),
				SystemInstruction: req.SystemInstruction,
				History:           toProtoHistory(req.History),
				UserMessage:       req.UserMessage,
				Tools:             toProtoTools(req.Tools),
				Temperature:       req.Temperature,
				MaxOutputTokens:   req.MaxOutputTokens,
				MaxToolIterations: req.MaxToolIterations,
			},
		},
	}); err != nil {
		cancel()
		return nil, decodeGRPCError(err)
	}

	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		defer cancel()
		defer func() { _ = stream.CloseSend() }()

		emit := func(ev StreamEvent) bool {
			select {
			case out <- ev:
				return true
			case <-streamCtx.Done():
				return false
			}
		}

		for {
			resp, rerr := stream.Recv()
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					return
				}
				emit(StreamEvent{Kind: EventError, Err: decodeGRPCError(rerr)})
				return
			}

			switch ev := resp.GetEvent().(type) {
			case *aiv1.StreamChatResponse_Status:
				if !emit(StreamEvent{
					Kind:      EventStatus,
					Stage:     ev.Status.GetStage(),
					ToolNames: ev.Status.GetToolNames(),
				}) {
					return
				}
			case *aiv1.StreamChatResponse_Delta:
				if !emit(StreamEvent{
					Kind:      EventDelta,
					TextDelta: ev.Delta.GetText(),
				}) {
					return
				}
			case *aiv1.StreamChatResponse_ToolCallBatch:
				calls := ev.ToolCallBatch.GetCalls()
				results := make([]*aiv1.ToolCallResult, len(calls))
				var wg sync.WaitGroup
				for i, call := range calls {
					idx := i
					tc := ToolCall{
						CallID:        call.GetCallId(),
						ToolName:      call.GetToolName(),
						ArgumentsJSON: call.GetArgumentsJson(),
					}
					wg.Add(1)
					go func() {
						defer wg.Done()
						resJSON := `{"error":"tool executor not configured"}`
						isErr := true
						defer func() {
							if r := recover(); r != nil {
								resJSON = `{"error":"tool execution panicked"}`
								isErr = true
							}
							results[idx] = &aiv1.ToolCallResult{
								CallId:     tc.CallID,
								ToolName:   tc.ToolName,
								ResultJson: resJSON,
								IsError:    isErr,
							}
						}()
						if execTool != nil {
							resJSON, isErr = execTool(streamCtx, tc)
						}
					}()
				}
				wg.Wait()

				if err := stream.Send(&aiv1.StreamChatRequest{
					Payload: &aiv1.StreamChatRequest_ToolResultBatch{
						ToolResultBatch: &aiv1.ToolResultBatch{Results: results},
					},
				}); err != nil {
					emit(StreamEvent{Kind: EventError, Err: decodeGRPCError(err)})
					return
				}
			case *aiv1.StreamChatResponse_Done:
				d := ev.Done
				emit(StreamEvent{
					Kind: EventDone,
					Done: &StreamDoneResult{
						FullText:      d.GetFullText(),
						Usage:         fromProtoUsage(d.GetUsage()),
						ModelUsed:     d.GetModelUsed(),
						FinishReason:  d.GetFinishReason(),
						ExecutedTools: d.GetExecutedTools(),
						UsedFallback:  d.GetUsedFallback(),
					},
				})
				return
			}
		}
	}()

	return out, nil
}

func withMaxStreamDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= MaxStreamTimeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, MaxStreamTimeout)
}

func toProtoHistory(msgs []ChatMessage) []*aiv1.ChatMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]*aiv1.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		role := aiv1.ChatRole_CHAT_ROLE_MODEL
		if m.Role == RoleUser {
			role = aiv1.ChatRole_CHAT_ROLE_USER
		}
		out = append(out, &aiv1.ChatMessage{Role: role, Content: m.Content})
	}
	return out
}

func toProtoTools(tools []ToolDeclaration) []*aiv1.ToolDeclaration {
	if len(tools) == 0 {
		return nil
	}
	out := make([]*aiv1.ToolDeclaration, 0, len(tools))
	for _, td := range tools {
		out = append(out, &aiv1.ToolDeclaration{
			Name:                 td.Name,
			Description:          td.Description,
			ParametersJsonSchema: td.ParametersJSONSchema,
		})
	}
	return out
}
