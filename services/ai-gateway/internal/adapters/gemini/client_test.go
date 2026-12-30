package geminiadapter

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/genai"

	"discareer.co.uk/ai-gateway/internal/domain"
)

func TestSanitizeSchemaForGemini(t *testing.T) {
	raw := `{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"$id": "https://discareer.co.uk/schemas/cv.json",
		"$anchor": "cv_root",
		"$comment": "internal note",
		"type": "object",
		"required": ["full_name"],
		"properties": {
			"full_name": {
				"type": "string",
				"minLength": 2,
				"examples": ["Ada Lovelace"],
				"description": "Candidate name"
			},
			"email": {
				"type": "string",
				"format": "email"
			},
			"updated_at": {
				"type": "string",
				"format": "date-time"
			},
			"skills": {
				"type": "array",
				"items": {
					"type": "string",
					"pattern": "^[a-z]+$"
				}
			}
		}
	}`

	sanitized, err := SanitizeSchemaForGemini(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, forbidden := range []string{"$schema", "$id", "$anchor", "$comment"} {
		if _, exists := sanitized[forbidden]; exists {
			t.Fatalf("expected %s to be stripped", forbidden)
		}
	}
	propsCheck := sanitized["properties"].(map[string]any)
	if _, exists := propsCheck["email"].(map[string]any)["format"]; exists {
		t.Fatal("expected unsupported format 'email' to be stripped")
	}
	if gotFmt := propsCheck["updated_at"].(map[string]any)["format"]; gotFmt != "date-time" {
		t.Fatalf("expected supported format 'date-time' preserved, got %v", gotFmt)
	}
	props := sanitized["properties"].(map[string]any)
	fn := props["full_name"].(map[string]any)
	if _, exists := fn["minLength"]; exists {
		t.Fatal("expected unsupported minLength to be stripped")
	}
	if _, exists := fn["examples"]; exists {
		t.Fatal("expected unsupported examples to be stripped")
	}
	if fn["description"] != "Candidate name" {
		t.Fatalf("expected supported description preserved, got %v", fn["description"])
	}
	skills := props["skills"].(map[string]any)
	items := skills["items"].(map[string]any)
	if _, exists := items["pattern"]; exists {
		t.Fatal("expected unsupported pattern inside items to be stripped")
	}
}

func TestConvertResponse_FiltersThoughtAndPreservesSignature(t *testing.T) {
	resp := &genai.GenerateContentResponse{
		Candidates: []*genai.Candidate{
			{
				FinishReason: genai.FinishReasonStop,
				Content: &genai.Content{
					Parts: []*genai.Part{
						{Text: "internal chain of thought", Thought: true, ThoughtSignature: []byte("opaque-sig")},
						{Text: `{"ok":true}`, Thought: false},
					},
				},
			},
		},
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
			PromptTokenCount:     100,
			CandidatesTokenCount: 25,
			TotalTokenCount:      125,
		},
	}

	got, err := convertResponse(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Text != `{"ok":true}` {
		t.Fatalf("expected visible text without thought, got %q", got.Text)
	}
	if len(got.Parts) != 2 || !got.Parts[0].IsThought || string(got.Parts[0].ThoughtSignature) != "opaque-sig" {
		t.Fatalf("expected thought signature preserved on domain.ModelPart, got %+v", got.Parts)
	}
}

func TestConvertResponse_MapsSafetyBlock(t *testing.T) {
	resp := &genai.GenerateContentResponse{
		Candidates: []*genai.Candidate{
			{FinishReason: genai.FinishReasonSafety},
		},
	}
	_, err := convertResponse(resp)
	if !errors.Is(err, domain.ErrSafetyBlocked) {
		t.Fatalf("expected ErrSafetyBlocked, got %v", err)
	}
}

func TestClassifyProviderError(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		expected error
	}{
		{"404", genai.APIError{Code: 404, Message: "model missing"}, domain.ErrModelNotFound},
		{"429", genai.APIError{Code: 429, Message: "quota"}, domain.ErrRateLimited},
		{"400", genai.APIError{Code: 400, Message: "bad request"}, domain.ErrInvalidInput},
		{"503", genai.APIError{Code: 503, Message: "overloaded"}, domain.ErrProviderUnavailable},
		{"timeout", context.DeadlineExceeded, domain.ErrTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyProviderError(context.Background(), tc.err)
			if !errors.Is(got, tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

func TestToGenAIContents_NeverEmitsEmptyDataPartAndPreservesSignature(t *testing.T) {
	turns := []domain.ConversationTurn{
		{
			Role: domain.ChatRoleModel,
			Parts: []domain.ModelPart{
				{Text: "", IsThought: false}, // empty finish chunk must be dropped
				{Text: "", IsThought: true, ThoughtSignature: []byte("standalone-sig")},
				{FunctionCall: &domain.ToolCall{ID: "c1", Name: "check_uk_sponsor", ArgumentsJSON: `{"company_name":"Monzo"}`}},
			},
		},
	}

	contents, err := toGenAIContents(turns)
	if err != nil {
		t.Fatalf("toGenAIContents failed: %v", err)
	}
	if len(contents) != 1 || len(contents[0].Parts) != 1 {
		t.Fatalf("expected exactly 1 non-empty FunctionCall part, got %+v", contents)
	}
	p := contents[0].Parts[0]
	if p.FunctionCall == nil || string(p.ThoughtSignature) != "standalone-sig" {
		t.Fatalf("expected FunctionCall with carried ThoughtSignature, got %+v", p)
	}
}
