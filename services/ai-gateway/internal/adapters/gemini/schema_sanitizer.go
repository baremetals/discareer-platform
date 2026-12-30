package geminiadapter

import (
	"encoding/json"
	"fmt"

	"discareer.co.uk/ai-gateway/internal/domain"
)

// geminiSupportedSchemaKeywords mirrors the JSON Schema subset safely accepted by
// google.golang.org/genai GenerateContentConfig.ResponseJsonSchema (stripping $schema, $id, $anchor, $comment, etc.).
var geminiSupportedSchemaKeywords = map[string]struct{}{
	"$defs":                {},
	"$ref":                 {},
	"type":                 {},
	"format":               {},
	"title":                {},
	"description":          {},
	"enum":                 {},
	"items":                {},
	"prefixItems":          {},
	"minItems":             {},
	"maxItems":             {},
	"minimum":              {},
	"maximum":              {},
	"anyOf":                {},
	"oneOf":                {},
	"properties":           {},
	"additionalProperties": {},
	"required":             {},
	"propertyOrdering":     {},
}

var geminiSupportedFormats = map[string]struct{}{
	"date-time": {},
	"date":      {},
	"time":      {},
	"enum":      {},
}

// SanitizeSchemaForGemini parses a JSON Schema string and returns a cloned structure
// containing only keywords and formats accepted by Gemini's ResponseJsonSchema.
func SanitizeSchemaForGemini(rawJSON string) (map[string]any, error) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return nil, domain.NewError(domain.ErrInvalidInput, "INVALID_INPUT", fmt.Sprintf("invalid json_schema: %v", err))
	}
	return sanitizeSchemaObject(parsed), nil
}

func sanitizeSchemaObject(obj map[string]any) map[string]any {
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		if _, allowed := geminiSupportedSchemaKeywords[k]; !allowed {
			continue
		}
		switch k {
		case "format":
			if fmtStr, ok := v.(string); ok {
				if _, supported := geminiSupportedFormats[fmtStr]; supported {
					out[k] = fmtStr
				}
			}
		case "properties", "$defs":
			if m, ok := v.(map[string]any); ok {
				nested := make(map[string]any, len(m))
				for propName, propVal := range m {
					if propObj, ok := propVal.(map[string]any); ok {
						nested[propName] = sanitizeSchemaObject(propObj)
					} else {
						nested[propName] = propVal
					}
				}
				out[k] = nested
			}
		case "items", "additionalProperties":
			if subObj, ok := v.(map[string]any); ok {
				out[k] = sanitizeSchemaObject(subObj)
			} else {
				out[k] = v
			}
		case "anyOf", "oneOf", "prefixItems":
			if arr, ok := v.([]any); ok {
				cleaned := make([]any, 0, len(arr))
				for _, item := range arr {
					if subObj, ok := item.(map[string]any); ok {
						cleaned = append(cleaned, sanitizeSchemaObject(subObj))
					} else {
						cleaned = append(cleaned, item)
					}
				}
				out[k] = cleaned
			}
		default:
			out[k] = v
		}
	}
	return out
}
