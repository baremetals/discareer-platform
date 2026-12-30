package geminiadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/genai"

	"discareer.co.uk/ai-gateway/internal/domain"
)

type Client struct {
	sdk *genai.Client
}

func NewClient(ctx context.Context, apiKey string) (*Client, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("GEMINI_API_KEY is required")
	}
	sdk, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("init google genai client: %w", err)
	}
	return &Client{sdk: sdk}, nil
}

func (c *Client) Name() string { return "gemini_api" }

func (c *Client) Ready() bool { return c != nil && c.sdk != nil }

func (c *Client) Generate(ctx context.Context, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
	if c == nil || c.sdk == nil {
		return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "gemini client not initialized")
	}

	parts := make([]*genai.Part, 0, 1+len(req.Attachments))
	parts = append(parts, genai.NewPartFromText(req.UserPrompt))
	for _, att := range req.Attachments {
		parts = append(parts, genai.NewPartFromBytes(att.Data, att.MIMEType))
	}
	contents := []*genai.Content{
		genai.NewContentFromParts(parts, genai.RoleUser),
	}

	cfg, err := buildGenerateConfig(req)
	if err != nil {
		return nil, err
	}

	resp, err := c.sdk.Models.GenerateContent(ctx, req.Model, contents, cfg)
	if err != nil {
		return nil, classifyProviderError(ctx, err)
	}
	return convertResponse(resp)
}

func buildGenerateConfig(req domain.ProviderRequest) (*genai.GenerateContentConfig, error) {
	cfg := &genai.GenerateContentConfig{
		SafetySettings: defaultSafetySettings(),
	}
	if strings.TrimSpace(req.SystemInstruction) != "" {
		cfg.SystemInstruction = genai.NewContentFromText(req.SystemInstruction, genai.RoleUser)
	}
	if req.Temperature != nil {
		t := *req.Temperature
		cfg.Temperature = &t
	}
	if req.MaxOutputTokens != nil {
		cfg.MaxOutputTokens = *req.MaxOutputTokens
	}
	if req.ThinkingBudget != nil {
		b := *req.ThinkingBudget
		cfg.ThinkingConfig = &genai.ThinkingConfig{
			ThinkingBudget: &b,
		}
	}
	if strings.TrimSpace(req.ResponseJSONSchema) != "" {
		sanitized, err := SanitizeSchemaForGemini(req.ResponseJSONSchema)
		if err != nil {
			return nil, err
		}
		cfg.ResponseMIMEType = "application/json"
		cfg.ResponseJsonSchema = sanitized
	}
	return cfg, nil
}

func defaultSafetySettings() []*genai.SafetySetting {
	return []*genai.SafetySetting{
		{Category: genai.HarmCategoryHarassment, Threshold: genai.HarmBlockThresholdBlockMediumAndAbove},
		{Category: genai.HarmCategoryHateSpeech, Threshold: genai.HarmBlockThresholdBlockMediumAndAbove},
		{Category: genai.HarmCategorySexuallyExplicit, Threshold: genai.HarmBlockThresholdBlockMediumAndAbove},
		{Category: genai.HarmCategoryDangerousContent, Threshold: genai.HarmBlockThresholdBlockMediumAndAbove},
	}
}

func convertResponse(resp *genai.GenerateContentResponse) (*domain.ProviderResponse, error) {
	if resp == nil {
		return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "nil response from gemini")
	}

	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" && resp.PromptFeedback.BlockReason != genai.BlockedReasonUnspecified {
		return nil, domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", fmt.Sprintf("prompt blocked: %s", resp.PromptFeedback.BlockReason))
	}

	if len(resp.Candidates) == 0 {
		return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "gemini returned no candidates")
	}

	cand := resp.Candidates[0]
	finishReason := string(cand.FinishReason)
	if finishReason == "" {
		finishReason = "STOP"
	}

	switch cand.FinishReason {
	case genai.FinishReasonSafety, genai.FinishReasonBlocklist, genai.FinishReasonProhibitedContent, genai.FinishReasonSPII, genai.FinishReasonRecitation:
		return nil, domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", fmt.Sprintf("response blocked: %s", finishReason))
	}

	out := &domain.ProviderResponse{
		FinishReason: finishReason,
	}
	if resp.UsageMetadata != nil {
		out.Usage = domain.UsageMetadata{
			InputTokens:  resp.UsageMetadata.PromptTokenCount,
			OutputTokens: resp.UsageMetadata.CandidatesTokenCount,
			TotalTokens:  resp.UsageMetadata.TotalTokenCount,
		}
	}

	if cand.Content != nil {
		var visibleText strings.Builder
		for _, p := range cand.Content.Parts {
			if p == nil {
				continue
			}
			mp := domain.ModelPart{
				Text:      p.Text,
				IsThought: p.Thought,
			}
			if len(p.ThoughtSignature) > 0 {
				mp.ThoughtSignature = append([]byte(nil), p.ThoughtSignature...)
			}
			if p.FunctionCall != nil {
				argsBytes, _ := json.Marshal(p.FunctionCall.Args)
				mp.FunctionCall = &domain.ToolCall{
					ID:            p.FunctionCall.ID,
					Name:          p.FunctionCall.Name,
					ArgumentsJSON: string(argsBytes),
				}
			}
			out.Parts = append(out.Parts, mp)
			if !p.Thought && p.Text != "" {
				visibleText.WriteString(p.Text)
			}
		}
		out.Text = visibleText.String()
	}

	return out, nil
}

func classifyProviderError(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return domain.NewError(domain.ErrTimeout, "TIMEOUT", "gemini request timed out")
	}
	if errors.Is(err, context.Canceled) {
		return domain.NewError(domain.ErrTimeout, "TIMEOUT", "request canceled")
	}

	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case 400:
			return domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", apiErr.Message)
		case 404:
			return domain.NewError(domain.ErrModelNotFound, "MODEL_NOT_FOUND", apiErr.Message)
		case 429:
			return domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", apiErr.Message)
		case 408, 504:
			return domain.NewError(domain.ErrTimeout, "TIMEOUT", apiErr.Message)
		default:
			return domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", apiErr.Message)
		}
	}

	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "429") || strings.Contains(msg, "resource_exhausted") {
		return domain.NewError(domain.ErrRateLimited, "RATE_LIMITED", err.Error())
	}
	if strings.Contains(msg, "404") || strings.Contains(msg, "not found") {
		return domain.NewError(domain.ErrModelNotFound, "MODEL_NOT_FOUND", err.Error())
	}
	return domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", err.Error())
}
