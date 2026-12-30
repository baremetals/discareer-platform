//go:build integration

package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/ai-gateway/internal/adapters/memory"
	"discareer.co.uk/ai-gateway/internal/adapters/resilience"
	schemaadapter "discareer.co.uk/ai-gateway/internal/adapters/schema"
	"discareer.co.uk/ai-gateway/internal/application"
	"discareer.co.uk/ai-gateway/internal/domain"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/testkit"
)

func TestAsyncPipeline_RealRabbitMQHappyDelayRetryAndDLQ(t *testing.T) {
	amqpURL := testkit.StartRabbitMQ(t)
	redisURL := testkit.StartRedis(t)

	otel.SetTextMapPropagator(propagation.TraceContext{})

	redisOpt, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("parse redis url: %v", err)
	}
	redisClient := redis.NewClient(redisOpt)
	defer func() { _ = redisClient.Close() }()

	var (
		mu             sync.Mutex
		retryPromptHit int
	)
	provider := &memory.FakeLLMProvider{
		Handler: func(_ int, req domain.ProviderRequest) (*domain.ProviderResponse, error) {
			switch req.UserPrompt {
			case "transient-once":
				mu.Lock()
				retryPromptHit++
				n := retryPromptHit
				mu.Unlock()
				if n == 1 {
					return nil, domain.NewError(domain.ErrProviderUnavailable, "PROVIDER_UNAVAILABLE", "503")
				}
				return &domain.ProviderResponse{Text: `{"ok":true,"recovered":true}`, FinishReason: "STOP"}, nil
			case "unsafe-prompt":
				return nil, domain.NewError(domain.ErrSafetyBlocked, "SAFETY_BLOCKED", "blocked")
			default:
				return &domain.ProviderResponse{Text: `{"ok":true}`, FinishReason: "STOP"}, nil
			}
		},
	}

	routerCfg := domain.ModelRouterConfig{
		domain.ModelTierFast: {PrimaryModel: "gemini-3.5-flash-lite"},
	}
	inf := application.NewInferenceService(
		provider,
		schemaadapter.NewValidator(16),
		nil,
		resilience.NewCircuitBreaker(10, 30*time.Second),
		&memory.FakeMetricsRecorder{},
		application.InferenceConfig{
			Models:     routerCfg,
			MaxRetries: 1,
			SleepFunc:  func(_ context.Context, _ time.Duration) error { return nil },
		},
	)

	pub := NewPublisher(amqpURL)
	defer func() { _ = pub.Close() }()

	jobState := resilience.NewRedisJobStateStore(redisClient)
	processor := application.NewAsyncJobProcessor(inf, jobState, pub)

	consumer := NewConsumer(amqpURL, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = consumer.Start(ctx, processor)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		_ = consumer.Close()
	}()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !consumer.Ready() {
		time.Sleep(100 * time.Millisecond)
	}
	if !consumer.Ready() {
		t.Fatal("ai-gateway consumer did not become ready")
	}

	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("dial verify conn: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("open verify channel: %v", err)
	}
	defer func() { _ = ch.Close() }()

	completedQ, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatalf("declare completedQ: %v", err)
	}
	if err := ch.QueueBind(completedQ.Name, events.AIJobCompletedRoutingKey("test-caller"), amqptopology.ExchangeName, false, nil); err != nil {
		t.Fatalf("bind completedQ: %v", err)
	}
	completedMsgs, err := ch.Consume(completedQ.Name, "", true, true, false, false, nil)
	if err != nil {
		t.Fatalf("consume completedQ: %v", err)
	}

	failedQ, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatalf("declare failedQ: %v", err)
	}
	if err := ch.QueueBind(failedQ.Name, events.AIJobFailedRoutingKey("test-caller"), amqptopology.ExchangeName, false, nil); err != nil {
		t.Fatalf("bind failedQ: %v", err)
	}
	failedMsgs, err := ch.Consume(failedQ.Name, "", true, true, false, false, nil)
	if err != nil {
		t.Fatalf("consume failedQ: %v", err)
	}

	dlqMsgs, err := ch.Consume(amqptopology.QueueAIJobsDLQ, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume ai.jobs.dlq: %v", err)
	}

	publishJob := func(jobID, prompt string) {
		t.Helper()
		tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
		sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
		tctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
			TraceID:    tid,
			SpanID:     sid,
			TraceFlags: trace.FlagsSampled,
		}))
		env, err := events.NewEnvelope(events.EventAIJobRequested, "req-"+jobID, events.AIJobRequestedPayload{
			JobID:         jobID,
			CallerService: "test-caller",
			TaskName:      "test_task",
			CorrelationID: "corr-" + jobID,
			ModelTier:     "fast",
			Mode:          "structured",
			UserPrompt:    prompt,
			JSONSchema:    `{"type":"object"}`,
			Attempt:       1,
		})
		if err != nil {
			t.Fatalf("NewEnvelope: %v", err)
		}
		otel.GetTextMapPropagator().Inject(tctx, events.TraceCarrier(env.Trace))
		body, _ := json.Marshal(env)
		if err := ch.PublishWithContext(context.Background(), amqptopology.ExchangeName, events.EventAIJobRequested, false, false, amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Body:         body,
		}); err != nil {
			t.Fatalf("publish job %s: %v", jobID, err)
		}
	}

	// 1. Happy path -> ai.job.completed.test-caller with traceparent
	publishJob("job-happy", "normal-prompt")
	select {
	case d := <-completedMsgs:
		var env events.Envelope
		if err := json.Unmarshal(d.Body, &env); err != nil {
			t.Fatalf("unmarshal happy env: %v", err)
		}
		var payload events.AIJobCompletedPayload
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			t.Fatalf("unmarshal happy payload: %v", err)
		}
		if payload.JobID != "job-happy" || payload.Output != `{"ok":true}` || env.Trace["traceparent"] == "" {
			t.Fatalf("unexpected happy completion: env=%+v payload=%+v", env.Trace, payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job-happy completion")
	}

	// 2. Transient error -> delayed via ai.jobs.retry (5s TTL) -> automatic redelivery -> completes!
	publishJob("job-retry", "transient-once")
	select {
	case d := <-completedMsgs:
		var env events.Envelope
		_ = json.Unmarshal(d.Body, &env)
		var payload events.AIJobCompletedPayload
		_ = json.Unmarshal(env.Payload, &payload)
		if payload.JobID != "job-retry" || payload.Output != `{"ok":true,"recovered":true}` {
			t.Fatalf("unexpected delayed retry completion: %+v", payload)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("timed out waiting for job-retry after 5s ai.jobs.retry delay")
	}

	// 3. Permanent safety error -> ai.job.failed.test-caller AND original message routed to ai.jobs.dlq
	publishJob("job-unsafe", "unsafe-prompt")
	select {
	case d := <-failedMsgs:
		var env events.Envelope
		_ = json.Unmarshal(d.Body, &env)
		var payload events.AIJobFailedPayload
		_ = json.Unmarshal(env.Payload, &payload)
		if payload.JobID != "job-unsafe" || payload.ErrorCode != "SAFETY_BLOCKED" || payload.Retryable {
			t.Fatalf("unexpected failed payload: %+v", payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job-unsafe failed event")
	}

	select {
	case d := <-dlqMsgs:
		var env events.Envelope
		_ = json.Unmarshal(d.Body, &env)
		var payload events.AIJobRequestedPayload
		_ = json.Unmarshal(env.Payload, &payload)
		if payload.JobID != "job-unsafe" {
			t.Fatalf("unexpected ai.jobs.dlq job_id: %q", payload.JobID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job-unsafe in ai.jobs.dlq")
	}
}
