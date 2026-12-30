package domain

type ModelTier string

const (
	ModelTierFast      ModelTier = "fast"
	ModelTierBalanced  ModelTier = "balanced"
	ModelTierReasoning ModelTier = "reasoning"
)

type Priority string

const (
	PriorityInteractive Priority = "interactive"
	PriorityBackground  Priority = "background"
)

type ChatRole string

const (
	ChatRoleUser  ChatRole = "user"
	ChatRoleModel ChatRole = "model"
)

type CallerMetadata struct {
	CallerService string
	TaskName      string
	UserID        string
	Priority      Priority
}

type Attachment struct {
	Data     []byte
	MIMEType string
}

type UsageMetadata struct {
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	LatencyMs    int64
}

type ToolCall struct {
	ID            string
	Name          string
	ArgumentsJSON string
}

// ModelPart represents a provider-agnostic model output part.
// ThoughtSignature carries opaque provider signature bytes so multi-turn tool calls
// preserve thinking context across Hexagonal boundaries without importing SDK types.
type ModelPart struct {
	Text             string
	IsThought        bool
	ThoughtSignature []byte
	FunctionCall     *ToolCall
}

type ChatTurn struct {
	Role    ChatRole
	Content string
}

type GenerateTextRequest struct {
	Meta              CallerMetadata
	Tier              ModelTier
	SystemInstruction string
	UserPrompt        string
	Attachments       []Attachment
	Temperature       *float32
	MaxOutputTokens   *int32
}

type GenerateTextResult struct {
	Text         string
	Usage        UsageMetadata
	ModelUsed    string
	FinishReason string
	UsedFallback bool
}

type GenerateStructuredRequest struct {
	Meta              CallerMetadata
	Tier              ModelTier
	SystemInstruction string
	UserPrompt        string
	Attachments       []Attachment
	JSONSchema        string
	Temperature       *float32
	MaxOutputTokens   *int32
}

type GenerateStructuredResult struct {
	JSONPayload  string
	Usage        UsageMetadata
	ModelUsed    string
	FinishReason string
	UsedFallback bool
	Repaired     bool
}

type ProviderRequest struct {
	Model              string
	SystemInstruction  string
	UserPrompt         string
	Attachments        []Attachment
	ResponseJSONSchema string
	Temperature        *float32
	MaxOutputTokens    *int32
	ThinkingBudget     *int32
}

type ProviderResponse struct {
	Text         string
	Parts        []ModelPart
	FinishReason string
	Usage        UsageMetadata
}

type TierConfig struct {
	PrimaryModel   string
	FallbackModel  string
	ThinkingBudget *int32
}

type ModelRouterConfig map[ModelTier]TierConfig
