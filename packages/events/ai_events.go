package events

import "strings"

const (
	EventAIJobRequested       = "ai.job.requested"
	EventAIJobCompletedPrefix = "ai.job.completed."
	EventAIJobFailedPrefix    = "ai.job.failed."

	MaxAsyncAttachmentBytes = 1 * 1024 * 1024 // 1 MB cap for RabbitMQ-carried attachments
	MaxAsyncJobAttempts     = 3
)

func AIJobCompletedRoutingKey(callerService string) string {
	return EventAIJobCompletedPrefix + strings.TrimSpace(callerService)
}

func AIJobFailedRoutingKey(callerService string) string {
	return EventAIJobFailedPrefix + strings.TrimSpace(callerService)
}

type AIJobAttachment struct {
	Data     []byte `json:"data"`
	MIMEType string `json:"mimeType"`
}

type AIJobRequestedPayload struct {
	JobID             string            `json:"jobId"`
	CallerService     string            `json:"callerService"`
	TaskName          string            `json:"taskName"`
	CorrelationID     string            `json:"correlationId"`
	UserID            string            `json:"userId,omitempty"`
	ModelTier         string            `json:"modelTier"` // fast | balanced | reasoning
	Mode              string            `json:"mode"`      // text | structured
	SystemInstruction string            `json:"systemInstruction,omitempty"`
	UserPrompt        string            `json:"userPrompt"`
	JSONSchema        string            `json:"jsonSchema,omitempty"`
	Attachments       []AIJobAttachment `json:"attachments,omitempty"`
	Temperature       *float32          `json:"temperature,omitempty"`
	MaxOutputTokens   *int32            `json:"maxOutputTokens,omitempty"`
	Attempt           int               `json:"attempt"`
}

type AIJobCompletedPayload struct {
	JobID         string `json:"jobId"`
	CallerService string `json:"callerService"`
	TaskName      string `json:"taskName"`
	CorrelationID string `json:"correlationId"`
	Output        string `json:"output"`
	ModelUsed     string `json:"modelUsed"`
	InputTokens   int32  `json:"inputTokens"`
	OutputTokens  int32  `json:"outputTokens"`
	TotalTokens   int32  `json:"totalTokens"`
	LatencyMs     int64  `json:"latencyMs"`
	UsedFallback  bool   `json:"usedFallback"`
	Repaired      bool   `json:"repaired"`
}

type AIJobFailedPayload struct {
	JobID         string `json:"jobId"`
	CallerService string `json:"callerService"`
	TaskName      string `json:"taskName"`
	CorrelationID string `json:"correlationId"`
	ErrorCode     string `json:"errorCode"`
	ErrorMessage  string `json:"errorMessage"`
	Retryable     bool   `json:"retryable"`
}
