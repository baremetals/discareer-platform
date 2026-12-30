package aiclient

import (
	"context"
	"encoding/json"
	"fmt"

	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

type StructuredRequest struct {
	Meta              CallerMeta
	Tier              ModelTier
	SystemInstruction string
	UserPrompt        string
	Attachments       []Attachment
	JSONSchema        string
	Temperature       *float32
	MaxOutputTokens   *int32
}

type StructuredResult[T any] struct {
	Data         T
	RawJSON      string
	Usage        Usage
	ModelUsed    string
	FinishReason string
	UsedFallback bool
	Repaired     bool
}

// GenerateStructured invokes ai-gateway with an enforced JSON Schema and unmarshals the validated payload into T.
func GenerateStructured[T any](ctx context.Context, c *Client, req StructuredRequest) (*StructuredResult[T], error) {
	callCtx, cancel := c.withUnaryDeadline(ctx)
	defer cancel()

	resp, err := c.rpc.GenerateStructured(callCtx, &aiv1.GenerateStructuredRequest{
		Meta:              toProtoMeta(req.Meta),
		Tier:              toProtoTier(req.Tier),
		SystemInstruction: req.SystemInstruction,
		UserPrompt:        req.UserPrompt,
		Attachments:       toProtoAttachments(req.Attachments),
		JsonSchema:        req.JSONSchema,
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
	})
	if err != nil {
		return nil, decodeGRPCError(err)
	}

	var parsed T
	if err := json.Unmarshal([]byte(resp.GetJsonPayload()), &parsed); err != nil {
		return nil, fmt.Errorf("%w: unmarshal response into %T: %v", ErrSchemaViolation, parsed, err)
	}

	return &StructuredResult[T]{
		Data:         parsed,
		RawJSON:      resp.GetJsonPayload(),
		Usage:        fromProtoUsage(resp.GetUsage()),
		ModelUsed:    resp.GetModelUsed(),
		FinishReason: resp.GetFinishReason(),
		UsedFallback: resp.GetUsedFallback(),
		Repaired:     resp.GetRepaired(),
	}, nil
}
