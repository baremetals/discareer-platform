//go:build integration

package rabbitmqadapter_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/core-api/internal/adapters/postgres"
	rabbitmqadapter "discareer.co.uk/core-api/internal/adapters/rabbitmq"
	"discareer.co.uk/core-api/internal/application"
	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/testkit"
)

func TestCompletionConsumer_RealRabbitMQAndPostgresProjectionWithDLQ(t *testing.T) {
	ctx := context.Background()

	schemaBytes, err := os.ReadFile(filepath.Join("..", "postgres", "testdata", "schema.sql"))
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	pgURL := testkit.StartPostgres(t, string(schemaBytes))
	amqpURL := testkit.StartRabbitMQ(t)

	repo, err := postgres.NewUserRepo(ctx, pgURL)
	if err != nil {
		t.Fatalf("NewUserRepo: %v", err)
	}
	defer repo.Close()

	created, err := repo.Create(ctx, &domain.User{
		Email:      "proj@discareer.co.uk",
		FirstName:  "Proj",
		LastName:   "User",
		FirebaseID: "fb_proj_1",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	userSvc := application.NewUserService(repo, repo, nil, nil, "")
	consumerCtx, cancelConsumer := context.WithCancel(ctx)
	consumer := rabbitmqadapter.NewCompletionConsumer(amqpURL, userSvc.HandleCompletionEvent)
	consumer.Start(consumerCtx)
	defer func() {
		cancelConsumer()
		consumer.Wait()
	}()

	// Wait until lazy consumer connects and declares topology.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if consumer.Ping(ctx) == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := consumer.Ping(ctx); err != nil {
		t.Fatalf("completion consumer did not connect: %v", err)
	}

	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("dial amqp: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("channel: %v", err)
	}
	defer func() { _ = ch.Close() }()

	// 1. Publish valid completion event -> updates Postgres users.user_metadata->completionFlags
	validEnv, err := events.NewEnvelope(events.EventUserCompletionUpdated, "req-comp-ok", events.UserCompletionUpdated{
		UserID:    created.ID,
		Flag:      domain.CompletionFlagApplications,
		Completed: true,
	})
	if err != nil {
		t.Fatalf("NewEnvelope: %v", err)
	}
	validBody, _ := json.Marshal(validEnv)
	if err := ch.PublishWithContext(ctx, amqptopology.ExchangeName, events.EventUserCompletionUpdated, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        validBody,
	}); err != nil {
		t.Fatalf("publish valid event: %v", err)
	}

	pollDeadline := time.Now().Add(8 * time.Second)
	var updatedFlag bool
	for time.Now().Before(pollDeadline) {
		summary, sErr := repo.GetCompletionSummary(ctx, "fb_proj_1")
		if sErr == nil && summary.Flags[domain.CompletionFlagApplications] {
			updatedFlag = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !updatedFlag {
		t.Fatalf("timed out waiting for completionFlags[has_applications] == true in Postgres")
	}

	// 2. Publish malformed JSON AND unknown flag -> both must land in core-api.completion-events.dlq
	dlqMsgs, err := ch.Consume(amqptopology.QueueCoreAPICompletionEventsDLQ, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume dlq: %v", err)
	}

	if err := ch.PublishWithContext(ctx, amqptopology.ExchangeName, events.EventUserCompletionUpdated, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        []byte("{not-json"),
	}); err != nil {
		t.Fatalf("publish malformed: %v", err)
	}

	badFlagEnv, _ := events.NewEnvelope(events.EventUserCompletionUpdated, "req-comp-bad", events.UserCompletionUpdated{
		UserID:    created.ID,
		Flag:      "not_a_real_flag",
		Completed: true,
	})
	badFlagBody, _ := json.Marshal(badFlagEnv)
	if err := ch.PublishWithContext(ctx, amqptopology.ExchangeName, events.EventUserCompletionUpdated, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        badFlagBody,
	}); err != nil {
		t.Fatalf("publish unknown flag: %v", err)
	}

	for i := 0; i < 2; i++ {
		select {
		case <-dlqMsgs:
		case <-time.After(8 * time.Second):
			t.Fatalf("timed out waiting for DLQ message %d/2 on %s", i+1, amqptopology.QueueCoreAPICompletionEventsDLQ)
		}
	}
}
