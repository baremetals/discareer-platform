package aiclientadapter

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"discareer.co.uk/aiclient"
	"discareer.co.uk/core-api/internal/domain"
)

const cvParsingSystemPrompt = `You are an expert CV parsing API. Your sole task is to analyze the provided CV content (from text or file) and return a single, valid JSON object matching the provided schema.
Look at the very top of the CV for full_name and be culturally inclusive. Extract all work_experiences, education_history, skills, contact details, and summary accurately without fabricating information.`

const cvParsingJSONSchema = `{
  "type": "object",
  "properties": {
    "full_name": {"type": "string"},
    "email": {"type": "string"},
    "phone_number": {"type": "string"},
    "linkedin_url": {"type": "string"},
    "professional_url": {"type": "string"},
    "professional_summary": {"type": "string"},
    "skills": {"type": "array", "items": {"type": "string"}},
    "location": {"type": "string"},
    "work_experiences": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "company_name": {"type": "string"},
          "job_title": {"type": "string"},
          "start_date": {"type": "string"},
          "end_date": {"type": "string"},
          "employment_type": {"type": "string"},
          "location": {"type": "string"},
          "location_type": {"type": "string"},
          "is_current_role": {"type": "boolean"},
          "achievements": {"type": "string"}
        }
      }
    },
    "education_history": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "institution_name": {"type": "string"},
          "degree": {"type": "string"},
          "field_of_study": {"type": "string"},
          "start_date": {"type": "string"},
          "end_date": {"type": "string"},
          "location": {"type": "string"},
          "is_currently_studying": {"type": "boolean"},
          "grade": {"type": "string"},
          "description": {"type": "string"}
        }
      }
    }
  }
}`

type CVAIAdapter struct {
	client *aiclient.Client
}

func NewCVAIAdapter(client *aiclient.Client) *CVAIAdapter {
	return &CVAIAdapter{client: client}
}

func (a *CVAIAdapter) ParseCVText(ctx context.Context, userID int64, cvText string) (*domain.CVParsedResult, error) {
	temp := float32(0.1)
	res, err := aiclient.GenerateStructured[domain.CVParsedResult](ctx, a.client, aiclient.StructuredRequest{
		Meta: aiclient.CallerMeta{
			CallerService: "core-api",
			TaskName:      "cv_parse_text",
			UserID:        strconv.FormatInt(userID, 10),
			Priority:      aiclient.PriorityInteractive,
		},
		Tier:              aiclient.TierBalanced,
		SystemInstruction: cvParsingSystemPrompt,
		UserPrompt:        cvText,
		JSONSchema:        cvParsingJSONSchema,
		Temperature:       &temp,
	})
	if err != nil {
		return nil, mapAIError(err)
	}
	return &res.Data, nil
}

func (a *CVAIAdapter) ParseCVFile(ctx context.Context, userID int64, fileBytes []byte, mimeType string) (*domain.CVParsedResult, error) {
	temp := float32(0.1)
	res, err := aiclient.GenerateStructured[domain.CVParsedResult](ctx, a.client, aiclient.StructuredRequest{
		Meta: aiclient.CallerMeta{
			CallerService: "core-api",
			TaskName:      "cv_parse_file",
			UserID:        strconv.FormatInt(userID, 10),
			Priority:      aiclient.PriorityInteractive,
		},
		Tier:              aiclient.TierBalanced,
		SystemInstruction: cvParsingSystemPrompt,
		UserPrompt:        "Please analyze the attached CV file in detail. Extract all professional experience, education, skills, and contact information into the required JSON format.",
		Attachments: []aiclient.Attachment{
			{Data: fileBytes, MIMEType: mimeType},
		},
		JSONSchema:  cvParsingJSONSchema,
		Temperature: &temp,
	})
	if err != nil {
		return nil, mapAIError(err)
	}
	return &res.Data, nil
}

func (a *CVAIAdapter) RewriteCVSection(ctx context.Context, userID int64, fullCVContext, targetText string) (string, error) {
	prompt := fmt.Sprintf(`You are an expert CV and Resume editor.
Your task is to rewrite a specific section of the user's CV to improve its professional tone, clarity, and impact, while ensuring it remains consistent with the rest of their CV context.

## FULL CV CONTEXT
%s

## CURRENT SECTION TO REWRITE
%s

## INSTRUCTIONS
1. Analyze the 'CURRENT SECTION TO REWRITE'.
2. Rewrite it to sound more professional, action-oriented, and impactful.
3. Ensure the rewritten text aligns perfectly with the tone, facts, and experience level present in the 'FULL CV CONTEXT'. Do NOT hallucinate new experiences, skills, or employment gaps.
4. ONLY return the rewritten text. Do NOT wrap it in markdown blockquotes or add any conversational filler (e.g., "Here is the rewritten text:").
5. Format it exactly as it should be pasted back into a RichTextEditor. Use simple HTML tags like <p>, <ul>, <li>, <strong>, <em> if appropriate, or plain text with line breaks if the input is plain text. Do NOT output a fully formed HTML document (no <html>, <head>, or <body> tags).`, fullCVContext, targetText)

	res, err := a.client.GenerateText(ctx, aiclient.TextRequest{
		Meta: aiclient.CallerMeta{
			CallerService: "core-api",
			TaskName:      "cv_section_rewrite",
			UserID:        strconv.FormatInt(userID, 10),
			Priority:      aiclient.PriorityInteractive,
		},
		Tier:       aiclient.TierBalanced,
		UserPrompt: prompt,
	})
	if err != nil {
		return "", mapAIError(err)
	}
	return res.Text, nil
}

func mapAIError(err error) error {
	switch {
	case errors.Is(err, aiclient.ErrRateLimited):
		return fmt.Errorf("%w: %v", domain.ErrAIRateLimited, err)
	case errors.Is(err, aiclient.ErrCircuitOpen), errors.Is(err, aiclient.ErrProviderUnavailable), errors.Is(err, aiclient.ErrTimeout):
		return fmt.Errorf("%w: %v", domain.ErrAIUnavailable, err)
	case errors.Is(err, aiclient.ErrInvalidInput):
		return fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
	default:
		return fmt.Errorf("%w: %v", domain.ErrUpstreamAI, err)
	}
}
