package domain

import (
	"fmt"
	"strings"
)

const (
	DefaultMaxToolIterations = 4
	HardMaxToolIterations    = 6
	MaxToolsPerRequest       = 16
	MaxAsyncAttachmentBytes  = 1 * 1024 * 1024 // 1 MB cap for RabbitMQ-carried attachments
	MaxAsyncJobAttempts      = 3
)

type ToolDeclaration struct {
	Name                 string
	Description          string
	ParametersJSONSchema string
}

type ToolCallResult struct {
	CallID     string
	ToolName   string
	ResultJSON string
	IsError    bool
}

type ChatStartRequest struct {
	Meta              CallerMetadata
	Tier              ModelTier
	SystemInstruction string
	History           []ChatTurn
	UserMessage       string
	Tools             []ToolDeclaration
	Temperature       *float32
	MaxOutputTokens   *int32
	MaxToolIterations int
}

// ConversationTurn carries normalized chat messages, preserved model parts (including
// opaque ThoughtSignature bytes & FunctionCall parts), or batched tool results.
type ConversationTurn struct {
	Role        ChatRole
	Parts       []ModelPart
	ToolResults []ToolCallResult
}

type StreamTurnRequest struct {
	Model             string
	SystemInstruction string
	Contents          []ConversationTurn
	Tools             []ToolDeclaration
	Temperature       *float32
	MaxOutputTokens   *int32
	ThinkingBudget    *int32
}

type StreamChunk struct {
	TextDelta    string
	ModelPart    *ModelPart
	FinishReason string
	Usage        *UsageMetadata
}

type StreamEventKind string

const (
	StreamEventStatus        StreamEventKind = "status"
	StreamEventDelta         StreamEventKind = "delta"
	StreamEventToolCallBatch StreamEventKind = "tool_call_batch"
	StreamEventDone          StreamEventKind = "done"
)

type StreamDoneResult struct {
	FullText      string
	Usage         UsageMetadata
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
	ToolCalls []ToolCall
	Done      *StreamDoneResult
}

func ValidateChatStartRequest(req ChatStartRequest) (int, error) {
	if err := ValidateCallerMetadata(req.Meta); err != nil {
		return 0, err
	}
	if err := ValidateTier(req.Tier); err != nil {
		return 0, err
	}
	if err := ValidatePromptAndParams(req.SystemInstruction, req.UserMessage, req.Temperature, req.MaxOutputTokens); err != nil {
		return 0, err
	}
	if len(req.Tools) > MaxToolsPerRequest {
		return 0, NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("too many tools declared (max %d)", MaxToolsPerRequest))
	}
	for i, td := range req.Tools {
		if strings.TrimSpace(td.Name) == "" {
			return 0, NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("tool[%d] name is required", i))
		}
		if len(td.ParametersJSONSchema) > MaxSchemaBytes {
			return 0, NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("tool[%d] schema exceeds %d bytes", i, MaxSchemaBytes))
		}
	}
	maxIters := req.MaxToolIterations
	if maxIters <= 0 {
		maxIters = DefaultMaxToolIterations
	}
	if maxIters > HardMaxToolIterations {
		return 0, NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("max_tool_iterations cannot exceed %d", HardMaxToolIterations))
	}
	return maxIters, nil
}

// AsyncJobRequest is the broker-agnostic domain representation of an ai.job.requested event.
type AsyncJobRequest struct {
	JobID             string
	CallerService     string
	TaskName          string
	CorrelationID     string
	UserID            string
	Tier              ModelTier
	Mode              string // "text" | "structured"
	SystemInstruction string
	UserPrompt        string
	JSONSchema        string
	Attachments       []Attachment
	Temperature       *float32
	MaxOutputTokens   *int32
	Attempt           int
	RequestID         string
}

type AsyncJobCompleted struct {
	JobID         string
	CallerService string
	TaskName      string
	CorrelationID string
	Output        string
	ModelUsed     string
	Usage         UsageMetadata
	UsedFallback  bool
	Repaired      bool
	RequestID     string
}

type AsyncJobFailed struct {
	JobID         string
	CallerService string
	TaskName      string
	CorrelationID string
	ErrorCode     string
	ErrorMessage  string
	Retryable     bool
	RequestID     string
}

type AsyncJobDisposition int

const (
	DispositionAck AsyncJobDisposition = iota
	DispositionDeadLetter
)

func ValidateAsyncJobRequest(job AsyncJobRequest) error {
	if strings.TrimSpace(job.JobID) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "job_id is required")
	}
	if strings.TrimSpace(job.CallerService) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "caller_service is required")
	}
	if strings.TrimSpace(job.TaskName) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "task_name is required")
	}
	if strings.TrimSpace(job.CorrelationID) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "correlation_id is required")
	}
	if job.Mode != "text" && job.Mode != "structured" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("unsupported async job mode %q", job.Mode))
	}
	totalAtt := 0
	for _, a := range job.Attachments {
		totalAtt += len(a.Data)
	}
	if totalAtt > MaxAsyncAttachmentBytes {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("async job attachments exceed %d byte limit", MaxAsyncAttachmentBytes))
	}
	return nil
}
