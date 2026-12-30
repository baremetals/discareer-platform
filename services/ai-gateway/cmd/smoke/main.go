package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/aiclient"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
)

type smokeRole struct {
	Role     string `json:"role"`
	Location string `json:"location"`
	IsUK     bool   `json:"is_uk"`
}

type amqpSmokePublisher struct {
	ch *amqp.Channel
}

func (p *amqpSmokePublisher) Publish(ctx context.Context, routingKey string, env events.Envelope) error {
	body, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return p.ch.PublishWithContext(ctx, amqptopology.ExchangeName, routingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    env.EventID,
		Timestamp:    env.OccurredAt,
		Body:         body,
	})
}

func main() {
	addr := flag.String("addr", "localhost:50052", "ai-gateway gRPC target")
	mode := flag.String("mode", "sync", "smoke mode: sync | all")
	flag.Parse()

	if *mode != "sync" && *mode != "all" {
		fmt.Fprintf(os.Stderr, "unsupported mode %q (use --mode sync or --mode all)\n", *mode)
		os.Exit(1)
	}

	client, err := aiclient.New(*addr, aiclient.WithUnaryTimeout(30*time.Second))
	if err != nil {
		fmt.Fprintf(os.Stderr, "dial %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Sync GenerateText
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

	// 2. Sync GenerateStructured[smokeRole]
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

	if *mode == "sync" {
		return
	}

	// 3. Bidi StreamChat with real multi-turn tool call
	meta.TaskName = "smoke_stream_tools"
	toolSchema := `{"type":"object","required":["company_name"],"properties":{"company_name":{"type":"string","description":"UK employer name"}}}`
	evCh, err := client.StreamChat(ctx, aiclient.ChatStartRequest{
		Meta:              meta,
		Tier:              aiclient.TierBalanced,
		SystemInstruction: "You are Gem, discareer's UK career assistant. Always call check_uk_sponsor when asked if a company sponsors visas, then reply in one concise sentence.",
		UserMessage:       "Is Monzo Bank on the UK licensed sponsor register?",
		Tools: []aiclient.ToolDeclaration{
			{
				Name:                 "check_uk_sponsor",
				Description:          "Checks if an employer is on the official UK Home Office Licensed Sponsor register.",
				ParametersJSONSchema: toolSchema,
			},
		},
	}, func(_ context.Context, call aiclient.ToolCall) (string, bool) {
		fmt.Printf("StreamChat ToolCall received: id=%s tool=%s args=%s\n", call.CallID, call.ToolName, call.ArgumentsJSON)
		return `{"company":"Monzo Bank Limited","is_licensed":true,"route":"Skilled Worker","rating":"A"}`, false
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "StreamChat start FAILED: %v\n", err)
		os.Exit(1)
	}

	var doneStream *aiclient.StreamDoneResult
	for ev := range evCh {
		switch ev.Kind {
		case aiclient.EventError:
			fmt.Fprintf(os.Stderr, "StreamChat FAILED: %v\n", ev.Err)
			os.Exit(1)
		case aiclient.EventDone:
			doneStream = ev.Done
		}
	}
	if doneStream == nil || len(doneStream.ExecutedTools) == 0 {
		fmt.Fprintf(os.Stderr, "StreamChat FAILED: expected tool call + done event, got %+v\n", doneStream)
		os.Exit(1)
	}
	fmt.Printf("StreamChat OK (model=%s, tools=%v, tokens=%d, latency=%dms): %s\n",
		doneStream.ModelUsed, doneStream.ExecutedTools, doneStream.Usage.TotalTokens, doneStream.Usage.LatencyMs, doneStream.FullText)

	// 4. Async RabbitMQ ai.jobs -> ai.job.completed.smoke-cli (RABBITMQ_URL strictly from env!)
	rabbitURL := strings.TrimSpace(os.Getenv("RABBITMQ_URL"))
	if rabbitURL == "" {
		fmt.Fprintln(os.Stderr, "RABBITMQ_URL env var is required for --mode all")
		os.Exit(1)
	}
	conn, err := amqp.Dial(rabbitURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ dial FAILED: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = conn.Close() }()

	ch, err := conn.Channel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ channel FAILED: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = ch.Close() }()

	if err := amqptopology.DeclareTopology(ch); err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ topology FAILED: %v\n", err)
		os.Exit(1)
	}

	replyQ, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ declare reply queue FAILED: %v\n", err)
		os.Exit(1)
	}
	if err := ch.QueueBind(replyQ.Name, events.AIJobCompletedRoutingKey("smoke-cli"), amqptopology.ExchangeName, false, nil); err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ bind reply queue FAILED: %v\n", err)
		os.Exit(1)
	}
	deliveries, err := ch.Consume(replyQ.Name, "", true, true, false, false, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "RabbitMQ consume reply queue FAILED: %v\n", err)
		os.Exit(1)
	}

	jobID, err := aiclient.EnqueueJob(ctx, &amqpSmokePublisher{ch: ch}, aiclient.EnqueueJobRequest{
		CallerService:     "smoke-cli",
		TaskName:          "smoke_async_structured",
		CorrelationID:     "corr-smoke-1",
		UserID:            "smoke-user",
		Tier:              aiclient.TierFast,
		Mode:              "structured",
		SystemInstruction: "Classify whether the URL title is a tech article.",
		UserPrompt:        "Title: Building Zero-Trust Go Microservices on Kubernetes",
		JSONSchema:        `{"type":"object","required":["category","confidence"],"properties":{"category":{"type":"string"},"confidence":{"type":"number"}}}`,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "EnqueueJob FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Async EnqueueJob OK (job_id=%s) — waiting for ai.job.completed.smoke-cli...\n", jobID)

	select {
	case d := <-deliveries:
		var env events.Envelope
		if err := json.Unmarshal(d.Body, &env); err != nil {
			fmt.Fprintf(os.Stderr, "Unmarshal reply envelope FAILED: %v\n", err)
			os.Exit(1)
		}
		var completed events.AIJobCompletedPayload
		if err := json.Unmarshal(env.Payload, &completed); err != nil {
			fmt.Fprintf(os.Stderr, "Unmarshal completed payload FAILED: %v\n", err)
			os.Exit(1)
		}
		if completed.JobID != jobID {
			fmt.Fprintf(os.Stderr, "Unexpected reply job_id=%s (want %s)\n", completed.JobID, jobID)
			os.Exit(1)
		}
		fmt.Printf("Async AI Job OK (job_id=%s, model=%s, tokens=%d, latency=%dms): %s\n",
			completed.JobID, completed.ModelUsed, completed.TotalTokens, completed.LatencyMs, completed.Output)
	case <-time.After(30 * time.Second):
		fmt.Fprintln(os.Stderr, "Timed out waiting for ai.job.completed.smoke-cli")
		os.Exit(1)
	}
}
