package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"discareer.co.uk/aiclient"
)

type smokeRole struct {
	Role     string `json:"role"`
	Location string `json:"location"`
	IsUK     bool   `json:"is_uk"`
}

func main() {
	addr := flag.String("addr", "localhost:50052", "ai-gateway gRPC target")
	mode := flag.String("mode", "sync", "smoke mode (sync)")
	flag.Parse()

	if *mode != "sync" {
		fmt.Fprintf(os.Stderr, "unsupported mode %q in 003A (use --mode sync)\n", *mode)
		os.Exit(1)
	}

	client, err := aiclient.New(*addr, aiclient.WithUnaryTimeout(30*time.Second))
	if err != nil {
		fmt.Fprintf(os.Stderr, "dial %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	meta := aiclient.CallerMeta{
		CallerService: "smoke-cli",
		TaskName:      "smoke_text",
		UserID:        "smoke-user",
		Priority:      aiclient.PriorityInteractive,
	}

	textResp, err := client.GenerateText(ctx, aiclient.TextRequest{
		Meta:              meta,
		Tier:              aiclient.TierFast,
		SystemInstruction: "Reply with one concise UK English sentence.",
		UserPrompt:        "Say hello to discareer platform engineers.",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "GenerateText FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("GenerateText OK (model=%s, tokens=%d, latency=%dms): %s\n",
		textResp.ModelUsed, textResp.Usage.TotalTokens, textResp.Usage.LatencyMs, textResp.Text)

	meta.TaskName = "smoke_structured"
	schema := `{"type":"object","required":["role","location","is_uk"],"properties":{"role":{"type":"string"},"location":{"type":"string"},"is_uk":{"type":"boolean"}}}`
	structResp, err := aiclient.GenerateStructured[smokeRole](ctx, client, aiclient.StructuredRequest{
		Meta:              meta,
		Tier:              aiclient.TierBalanced,
		SystemInstruction: "Extract role metadata into the exact required JSON schema.",
		UserPrompt:        "Graduate Backend Engineer in Manchester, UK — £42,000.",
		JSONSchema:        schema,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "GenerateStructured FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("GenerateStructured OK (model=%s, repaired=%v, tokens=%d, latency=%dms): %+v\n",
		structResp.ModelUsed, structResp.Repaired, structResp.Usage.TotalTokens, structResp.Usage.LatencyMs, structResp.Data)
}
