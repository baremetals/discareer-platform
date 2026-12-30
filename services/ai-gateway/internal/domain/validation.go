package domain

import (
	"fmt"
	"strings"
)

const (
	MaxAttachmentBytes      = 10 * 1024 * 1024 // 10 MB per attachment
	MaxTotalAttachmentBytes = 12 * 1024 * 1024 // 12 MB combined per request
	MaxPromptChars          = 200_000
	MaxSystemChars          = 64_000
	MaxSchemaBytes          = 64 * 1024 // 64 KB
	MaxAttachmentsPerReq    = 4
)

var allowedMIMETypes = map[string]struct{}{
	"application/pdf": {},
	"image/jpeg":      {},
	"image/png":       {},
	"image/webp":      {},
	"text/plain":      {},
}

func IsAllowedMIMEType(mimeType string) bool {
	normalized := strings.ToLower(strings.TrimSpace(mimeType))
	_, ok := allowedMIMETypes[normalized]
	return ok
}

func ValidateCallerMetadata(meta CallerMetadata) error {
	if strings.TrimSpace(meta.CallerService) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "caller_service is required")
	}
	if strings.TrimSpace(meta.TaskName) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "task_name is required")
	}
	if meta.Priority != PriorityInteractive && meta.Priority != PriorityBackground {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "priority must be interactive or background")
	}
	return nil
}

func ValidateTier(tier ModelTier) error {
	switch tier {
	case ModelTierFast, ModelTierBalanced, ModelTierReasoning:
		return nil
	default:
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("unsupported model tier: %q", tier))
	}
}

func ValidateAttachments(attachments []Attachment) error {
	if len(attachments) > MaxAttachmentsPerReq {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("too many attachments (max %d)", MaxAttachmentsPerReq))
	}
	total := 0
	for i, att := range attachments {
		if len(att.Data) == 0 {
			return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("attachment[%d] has empty data", i))
		}
		if len(att.Data) > MaxAttachmentBytes {
			return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("attachment[%d] exceeds %d byte limit", i, MaxAttachmentBytes))
		}
		if !IsAllowedMIMEType(att.MIMEType) {
			return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("attachment[%d] has disallowed mime_type %q", i, att.MIMEType))
		}
		total += len(att.Data)
	}
	if total > MaxTotalAttachmentBytes {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("combined attachments exceed %d byte limit", MaxTotalAttachmentBytes))
	}
	return nil
}

func ValidatePromptAndParams(systemInstruction, userPrompt string, temperature *float32, maxOutputTokens *int32) error {
	if strings.TrimSpace(userPrompt) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "user_prompt is required")
	}
	if len(userPrompt) > MaxPromptChars {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("user_prompt exceeds %d characters", MaxPromptChars))
	}
	if len(systemInstruction) > MaxSystemChars {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("system_instruction exceeds %d characters", MaxSystemChars))
	}
	if temperature != nil && (*temperature < 0.0 || *temperature > 2.0) {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "temperature must be between 0.0 and 2.0")
	}
	if maxOutputTokens != nil && (*maxOutputTokens <= 0 || *maxOutputTokens > 65536) {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "max_output_tokens must be between 1 and 65536")
	}
	return nil
}

func ValidateTextRequest(req GenerateTextRequest) error {
	if err := ValidateCallerMetadata(req.Meta); err != nil {
		return err
	}
	if err := ValidateTier(req.Tier); err != nil {
		return err
	}
	if err := ValidatePromptAndParams(req.SystemInstruction, req.UserPrompt, req.Temperature, req.MaxOutputTokens); err != nil {
		return err
	}
	return ValidateAttachments(req.Attachments)
}

func ValidateStructuredRequest(req GenerateStructuredRequest) error {
	if err := ValidateCallerMetadata(req.Meta); err != nil {
		return err
	}
	if err := ValidateTier(req.Tier); err != nil {
		return err
	}
	if err := ValidatePromptAndParams(req.SystemInstruction, req.UserPrompt, req.Temperature, req.MaxOutputTokens); err != nil {
		return err
	}
	if err := ValidateAttachments(req.Attachments); err != nil {
		return err
	}
	if strings.TrimSpace(req.JSONSchema) == "" {
		return NewError(ErrInvalidInput, "INVALID_INPUT", "json_schema is required")
	}
	if len(req.JSONSchema) > MaxSchemaBytes {
		return NewError(ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("json_schema exceeds %d byte limit", MaxSchemaBytes))
	}
	return nil
}

// NormaliseHistoryTurns enforces Gemini's alternating role contract, coalesces consecutive
// same-role turns, applies turn/character sliding windows, and guarantees the first turn is user.
func NormaliseHistoryTurns(turns []ChatTurn, maxTurns int, maxChars int) []ChatTurn {
	if len(turns) == 0 {
		return nil
	}

	coalesced := make([]ChatTurn, 0, len(turns))
	for _, t := range turns {
		text := strings.TrimSpace(t.Content)
		if text == "" {
			continue
		}
		role := t.Role
		if role != ChatRoleUser && role != ChatRoleModel {
			role = ChatRoleModel
		}
		if len(coalesced) > 0 && coalesced[len(coalesced)-1].Role == role {
			coalesced[len(coalesced)-1].Content += "\n\n" + text
		} else {
			coalesced = append(coalesced, ChatTurn{Role: role, Content: text})
		}
	}

	if maxTurns > 0 && len(coalesced) > maxTurns {
		coalesced = coalesced[len(coalesced)-maxTurns:]
	}

	if maxChars > 0 {
		budgeted := make([]ChatTurn, 0, len(coalesced))
		totalChars := 0
		for i := len(coalesced) - 1; i >= 0; i-- {
			turnLen := len(coalesced[i].Content)
			if len(budgeted) > 0 && totalChars+turnLen > maxChars {
				break
			}
			budgeted = append(budgeted, coalesced[i])
			totalChars += turnLen
		}
		for i, j := 0, len(budgeted)-1; i < j; i, j = i+1, j-1 {
			budgeted[i], budgeted[j] = budgeted[j], budgeted[i]
		}
		coalesced = budgeted
	}

	for len(coalesced) > 0 && coalesced[0].Role != ChatRoleUser {
		coalesced = coalesced[1:]
	}
	return coalesced
}
