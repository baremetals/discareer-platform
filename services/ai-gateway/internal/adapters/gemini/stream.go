package geminiadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/genai"

	"discareer.co.uk/ai-gateway/internal/domain"
)

func (c *Client) GenerateStream(ctx context.Context, req domain.StreamTurnRequest, onChunk func(domain.StreamChunk) error) error {
	if c == nil || c.sdk == nil {
		return domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "gemini client not initialized")
	}

	contents, err := toGenAIContents(req.Contents)
	if err != nil {
		return err
	}

	cfg, err := buildStreamConfig(req)
	if err != nil {
		return err
	}

	for resp, iterErr := range c.sdk.Models.GenerateContentStream(ctx, req.Model, contents, cfg) {
		if iterErr != nil {
			return classifyProviderError(ctx, iterErr)
		}
		if resp == nil {
			continue
		}

		if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" && resp.PromptFeedback.BlockReason != genai.BlockedReasonUnspecified {
			return domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", fmt.Sprintf("prompt blocked: %s", resp.PromptFeedback.BlockReason))
		}

		var usage *domain.UsageMetadata
		if resp.UsageMetadata != nil {
			usage = &domain.UsageMetadata{
				InputTokens:  resp.UsageMetadata.PromptTokenCount,
				OutputTokens: resp.UsageMetadata.CandidatesTokenCount,
				TotalTokens:  resp.UsageMetadata.TotalTokenCount,
			}
		}

		if len(resp.Candidates) == 0 {
			if usage != nil {
				if err := onChunk(domain.StreamChunk{Usage: usage}); err != nil {
					return err
				}
			}
			continue
		}

		cand := resp.Candidates[0]
		switch cand.FinishReason {
		case genai.FinishReasonSafety, genai.FinishReasonBlocklist, genai.FinishReasonProhibitedContent, genai.FinishReasonSPII, genai.FinishReasonRecitation:
			return domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", fmt.Sprintf("response blocked: %s", cand.FinishReason))
		}

		finishReason := string(cand.FinishReason)
		parts := []*genai.Part(nil)
		if cand.Content != nil {
			parts = cand.Content.Parts
		}

		if len(parts) == 0 {
			if finishReason != "" || usage != nil {
				if err := onChunk(domain.StreamChunk{FinishReason: finishReason, Usage: usage}); err != nil {
					return err
				}
			}
			continue
		}

		for i, p := range parts {
			if p == nil {
				continue
			}
			hasData := p.Text != "" || p.FunctionCall != nil || len(p.ThoughtSignature) > 0
			var mpPtr *domain.ModelPart
			if hasData {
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
				mpPtr = &mp
			}

			chunk := domain.StreamChunk{
				ModelPart: mpPtr,
			}
			if !p.Thought && p.Text != "" {
				chunk.TextDelta = p.Text
			}
			if i == len(parts)-1 {
				chunk.FinishReason = finishReason
				chunk.Usage = usage
			}
			if err := onChunk(chunk); err != nil {
				return err
			}
		}
	}

	return nil
}

func buildStreamConfig(req domain.StreamTurnRequest) (*genai.GenerateContentConfig, error) {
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
		cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingBudget: &b}
	}
	if len(req.Tools) > 0 {
		decls := make([]*genai.FunctionDeclaration, 0, len(req.Tools))
		for _, td := range req.Tools {
			fd := &genai.FunctionDeclaration{
				Name:        td.Name,
				Description: td.Description,
			}
			if strings.TrimSpace(td.ParametersJSONSchema) != "" {
				sanitized, err := SanitizeSchemaForGemini(td.ParametersJSONSchema)
				if err != nil {
					return nil, err
				}
				fd.ParametersJsonSchema = sanitized
			}
			decls = append(decls, fd)
		}
		cfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
	}
	return cfg, nil
}

func toGenAIContents(turns []domain.ConversationTurn) ([]*genai.Content, error) {
	out := make([]*genai.Content, 0, len(turns))
	for _, t := range turns {
		role := genai.Role(genai.RoleUser)
		if t.Role == domain.ChatRoleModel {
			role = genai.Role(genai.RoleModel)
		}

		if len(t.ToolResults) > 0 {
			parts := make([]*genai.Part, 0, len(t.ToolResults))
			for _, tr := range t.ToolResults {
				respMap := decodeToolResultMap(tr.ResultJSON, tr.IsError)
				parts = append(parts, &genai.Part{
					FunctionResponse: &genai.FunctionResponse{
						ID:       tr.CallID,
						Name:     tr.ToolName,
						Response: respMap,
					},
				})
			}
			out = append(out, genai.NewContentFromParts(parts, genai.RoleUser))
			continue
		}

		parts := make([]*genai.Part, 0, len(t.Parts))
		var pendingSig []byte
		for _, mp := range t.Parts {
			if mp.FunctionCall != nil {
				var args map[string]any
				if strings.TrimSpace(mp.FunctionCall.ArgumentsJSON) != "" {
					_ = json.Unmarshal([]byte(mp.FunctionCall.ArgumentsJSON), &args)
				}
				if args == nil {
					args = map[string]any{}
				}
				p := &genai.Part{
					FunctionCall: &genai.FunctionCall{
						ID:   mp.FunctionCall.ID,
						Name: mp.FunctionCall.Name,
						Args: args,
					},
				}
				if len(mp.ThoughtSignature) > 0 {
					p.ThoughtSignature = append([]byte(nil), mp.ThoughtSignature...)
				} else if len(pendingSig) > 0 {
					p.ThoughtSignature = append([]byte(nil), pendingSig...)
					pendingSig = nil
				}
				parts = append(parts, p)
				continue
			}
			if mp.Text != "" {
				p := &genai.Part{
					Text:    mp.Text,
					Thought: mp.IsThought,
				}
				if len(mp.ThoughtSignature) > 0 {
					p.ThoughtSignature = append([]byte(nil), mp.ThoughtSignature...)
				}
				parts = append(parts, p)
				continue
			}
			// Never emit a genai.Part with an empty data oneof (Gemini rejects it with 400).
			// Carry any standalone ThoughtSignature onto the next or last FunctionCall part.
			if len(mp.ThoughtSignature) > 0 {
				attached := false
				for i := len(parts) - 1; i >= 0; i-- {
					if parts[i].FunctionCall != nil && len(parts[i].ThoughtSignature) == 0 {
						parts[i].ThoughtSignature = append([]byte(nil), mp.ThoughtSignature...)
						attached = true
						break
					}
				}
				if !attached {
					pendingSig = append([]byte(nil), mp.ThoughtSignature...)
				}
			}
		}
		if len(parts) > 0 {
			out = append(out, genai.NewContentFromParts(parts, role))
		}
	}
	return out, nil
}

func decodeToolResultMap(resultJSON string, isError bool) map[string]any {
	trimmed := strings.TrimSpace(resultJSON)
	if isError {
		if trimmed == "" {
			return map[string]any{"error": "tool execution failed"}
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
			if _, hasErr := obj["error"]; !hasErr {
				return map[string]any{"error": obj}
			}
			return obj
		}
		return map[string]any{"error": trimmed}
	}
	if trimmed == "" {
		return map[string]any{"output": "ok"}
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
		return obj
	}
	return map[string]any{"output": trimmed}
}
