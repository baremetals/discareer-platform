package aiclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"

	"discareer.co.uk/events"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

type fakeStreamingGateway struct {
	aiv1.UnimplementedAIGatewayServiceServer
}

func (f *fakeStreamingGateway) StreamChat(stream grpc.BidiStreamingServer[aiv1.StreamChatRequest, aiv1.StreamChatResponse]) error {
	startMsg, err := stream.Recv()
	if err != nil {
		return err
	}
	if startMsg.GetStart() == nil {
		return errors.New("missing start")
	}

	_ = stream.Send(&aiv1.StreamChatResponse{
		Event: &aiv1.StreamChatResponse_Status{Status: &aiv1.StatusEvent{Stage: "thinking"}},
	})
	_ = stream.Send(&aiv1.StreamChatResponse{
		Event: &aiv1.StreamChatResponse_ToolCallBatch{
			ToolCallBatch: &aiv1.ToolCallBatch{
				Calls: []*aiv1.ToolCallRequest{
					{CallId: "c1", ToolName: "check_uk_sponsor", ArgumentsJson: `{"company":"Monzo"}`},
					{CallId: "c2", ToolName: "calc_salary", ArgumentsJson: `{"gross":55000}`},
				},
			},
		},
	})

	resMsg, err := stream.Recv()
	if err != nil {
		return err
	}
	batch := resMsg.GetToolResultBatch()
	if batch == nil || len(batch.GetResults()) != 2 {
		return errors.New("expected 2 batched tool results")
	}

	_ = stream.Send(&aiv1.StreamChatResponse{
		Event: &aiv1.StreamChatResponse_Delta{Delta: &aiv1.TextDelta{Text: "Monzo sponsors "}},
	})
	_ = stream.Send(&aiv1.StreamChatResponse{
		Event: &aiv1.StreamChatResponse_Delta{Delta: &aiv1.TextDelta{Text: "at £55k."}},
	})
	return stream.Send(&aiv1.StreamChatResponse{
		Event: &aiv1.StreamChatResponse_Done{
			Done: &aiv1.DoneEvent{
				FullText:      "Monzo sponsors at £55k.",
				ModelUsed:     "gemini-3.5-flash",
				FinishReason:  "STOP",
				ExecutedTools: []string{"check_uk_sponsor", "calc_salary"},
				Usage:         &aiv1.UsageMetadata{TotalTokens: 88},
			},
		},
	})
}

func TestAIClient_StreamChatToolBatchCallback(t *testing.T) {
	client, cleanup := dialFakeGateway(t, &fakeStreamingGateway{})
	defer cleanup()

	var (
		mu       sync.Mutex
		executed []string
	)
	evCh, err := client.StreamChat(context.Background(), ChatStartRequest{
		Meta:        CallerMeta{CallerService: "chat-service", TaskName: "job_consult", UserID: "u1", Priority: PriorityInteractive},
		Tier:        TierBalanced,
		UserMessage: "Check Monzo and £55k pay",
	}, func(_ context.Context, call ToolCall) (string, bool) {
		mu.Lock()
		executed = append(executed, call.ToolName)
		mu.Unlock()
		return `{"ok":true}`, false
	})
	if err != nil {
		t.Fatalf("StreamChat failed: %v", err)
	}

	var (
		deltas string
		done   *StreamDoneResult
	)
	for ev := range evCh {
		switch ev.Kind {
		case EventError:
			t.Fatalf("unexpected stream error: %v", ev.Err)
		case EventDelta:
			deltas += ev.TextDelta
		case EventDone:
			done = ev.Done
		}
	}

	if deltas != "Monzo sponsors at £55k." || done == nil || done.FullText != deltas || len(executed) != 2 {
		t.Fatalf("unexpected stream outcome: deltas=%q done=%+v executed=%v", deltas, done, executed)
	}
}

type fakePublisher struct {
	rk  string
	env events.Envelope
}

func (f *fakePublisher) Publish(_ context.Context, routingKey string, env events.Envelope) error {
	f.rk = routingKey
	f.env = env
	return nil
}

func TestAIClient_EnqueueJobTracePropagation(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	}))

	pub := &fakePublisher{}
	jobID, err := EnqueueJob(ctx, pub, EnqueueJobRequest{
		CallerService: "assessment-service",
		TaskName:      "score2_eval",
		CorrelationID: "sess-1",
		Tier:          TierReasoning,
		Mode:          "structured",
		UserPrompt:    "Evaluate roles",
		JSONSchema:    `{"type":"object"}`,
	})
	if err != nil {
		t.Fatalf("EnqueueJob failed: %v", err)
	}
	if jobID == "" || pub.rk != events.EventAIJobRequested {
		t.Fatalf("unexpected enqueue result: jobID=%q rk=%q", jobID, pub.rk)
	}
	if pub.env.Trace["traceparent"] == "" {
		t.Fatalf("expected W3C traceparent injected into envelope, got %+v", pub.env.Trace)
	}
	var payload events.AIJobRequestedPayload
	if err := json.Unmarshal(pub.env.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Attempt != 1 || payload.ModelTier != "reasoning" {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// Oversized attachment (>1MB) must be rejected before publishing.
	_, err = EnqueueJob(ctx, pub, EnqueueJobRequest{
		CallerService: "videos-service",
		TaskName:      "moderate",
		CorrelationID: "vid-1",
		Tier:          TierFast,
		Mode:          "structured",
		UserPrompt:    "Check thumbnail",
		Attachments:   []Attachment{{Data: make([]byte, events.MaxAsyncAttachmentBytes+1), MIMEType: "image/jpeg"}},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized async attachment, got %v", err)
	}
}

func TestAIClient_StreamChatRecoversToolPanic(t *testing.T) {
	client, cleanup := dialFakeGateway(t, &fakeStreamingGateway{})
	defer cleanup()

	evCh, err := client.StreamChat(context.Background(), ChatStartRequest{
		Meta:        CallerMeta{CallerService: "chat-service", TaskName: "panic_test", UserID: "u1", Priority: PriorityInteractive},
		Tier:        TierBalanced,
		UserMessage: "trigger panic",
	}, func(_ context.Context, call ToolCall) (string, bool) {
		if call.ToolName == "check_uk_sponsor" {
			panic("nil pointer inside tool callback")
		}
		return `{"ok":true}`, false
	})
	if err != nil {
		t.Fatalf("StreamChat failed: %v", err)
	}

	var done *StreamDoneResult
	for ev := range evCh {
		if ev.Kind == EventError {
			t.Fatalf("unexpected error: %v", ev.Err)
		}
		if ev.Kind == EventDone {
			done = ev.Done
		}
	}
	if done == nil {
		t.Fatal("expected stream to recover tool panic and complete cleanly")
	}
}
