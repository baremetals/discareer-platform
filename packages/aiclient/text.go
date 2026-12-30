package aiclient

import (
	"context"

	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

type TextRequest struct {
	Meta              CallerMeta
	Tier              ModelTier
	SystemInstruction string
	UserPrompt        string
	Attachments       []Attachment
	Temperature       *float32
	MaxOutputTokens   *int32
}

type TextResult struct {
	Text         string
	Usage        Usage
	ModelUsed    string
	FinishReason string
	UsedFallback bool
}

func (c *Client) GenerateText(ctx context.Context, req TextRequest) (*TextResult, error) {
	callCtx, cancel := c.withUnaryDeadline(ctx)
	defer cancel()

	resp, err := c.rpc.GenerateText(callCtx, &aiv1.GenerateTextRequest{
		Meta:              toProtoMeta(req.Meta),
		Tier:              toProtoTier(req.Tier),
		SystemInstruction: req.SystemInstruction,
		UserPrompt:        req.UserPrompt,
		Attachments:       toProtoAttachments(req.Attachments),
		Temperature:       req.Temperature,
		MaxOutputTokens:   req.MaxOutputTokens,
	})
	if err != nil {
		return nil, decodeGRPCError(err)
	}

	return &TextResult{
		Text:         resp.GetText(),
		Usage:        fromProtoUsage(resp.GetUsage()),
		ModelUsed:    resp.GetModelUsed(),
		FinishReason: resp.GetFinishReason(),
		UsedFallback: resp.GetUsedFallback(),
	}, nil
}
