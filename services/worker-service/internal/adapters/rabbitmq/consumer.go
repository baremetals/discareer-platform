package rabbitmqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
	amqptopology "discareer.co.uk/events/amqp"
	"discareer.co.uk/worker-service/internal/domain"
	"discareer.co.uk/worker-service/internal/ports"
)

const (
	prefetchCount         = 1
	perMessageTimeout     = 15 * time.Second
	retryPublishTimeout   = 5 * time.Second
	maxInAppRetryAttempts = 3
	retryAttemptHeader    = "x-retry-attempt"
)

var consumedQueues = []string{
	amqptopology.QueueNotificationsOTP,
	amqptopology.QueueNotificationsEmails,
	amqptopology.QueueNotificationsInApp,
}

type Consumer struct {
	amqpURL     string
	consumerTag string

	mu   sync.Mutex
	conn *amqp.Connection
}

func NewConsumer(amqpURL string) *Consumer {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker-service"
	}
	return &Consumer{
		amqpURL:     amqpURL,
		consumerTag: host,
	}
}

func (c *Consumer) Ping(_ context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || c.conn.IsClosed() {
		return errors.New("rabbitmq consumer disconnected")
	}
	return nil
}

func (c *Consumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// Start runs a resilient auto-reconnecting multi-queue consumer until ctx is cancelled.
func (c *Consumer) Start(ctx context.Context, handler ports.EventHandler) error {
	for {
		if ctx.Err() != nil {
			return nil
		}

		conn, err := amqp.Dial(c.amqpURL)
		if err != nil {
			slog.Error("rabbitmq consumer connect failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}

		setupCh, err := conn.Channel()
		if err != nil {
			_ = conn.Close()
			slog.Error("open setup channel failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		if err := amqptopology.DeclareTopology(setupCh); err != nil {
			_ = setupCh.Close()
			_ = conn.Close()
			slog.Error("declare topology failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		_ = setupCh.Close()

		c.mu.Lock()
		c.conn = conn
		c.mu.Unlock()

		// Per-session context: if ANY queue channel dies, cancel sibling consumers so the whole session reconnects cleanly.
		sessionCtx, cancelSession := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for _, queue := range consumedQueues {
			q := queue
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer cancelSession()
				c.consumeQueue(sessionCtx, conn, q, handler)
			}()
		}
		wg.Wait()
		cancelSession()

		_ = conn.Close()
		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("rabbitmq consumer session ended; reconnecting in 2s")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Consumer) consumeQueue(ctx context.Context, conn *amqp.Connection, queue string, handler ports.EventHandler) {
	ch, err := conn.Channel()
	if err != nil {
		slog.Error("open consumer channel failed", "queue", queue, "err", err)
		return
	}
	defer ch.Close()

	var retryCh *amqp.Channel
	var confirms chan amqp.Confirmation
	if queue == amqptopology.QueueNotificationsInApp {
		retryCh, err = conn.Channel()
		if err != nil {
			slog.Error("open retry publish channel failed", "queue", queue, "err", err)
			return
		}
		defer retryCh.Close()
		if err := retryCh.Confirm(false); err != nil {
			slog.Error("enable publisher confirms on retry channel failed", "queue", queue, "err", err)
			return
		}
		confirms = retryCh.NotifyPublish(make(chan amqp.Confirmation, 1))
	}

	if err := ch.Qos(prefetchCount, 0, false); err != nil {
		slog.Error("set qos failed", "queue", queue, "err", err)
		return
	}

	tag := fmt.Sprintf("%s-%s", c.consumerTag, queue)
	deliveries, err := ch.Consume(queue, tag, false, false, false, false, nil)
	if err != nil {
		slog.Error("register consumer failed", "queue", queue, "err", err)
		return
	}

	slog.Info("worker-service consuming queue", "queue", queue, "consumer_tag", tag)
	for {
		select {
		case <-ctx.Done():
			_ = ch.Cancel(tag, false)
			return
		case d, ok := <-deliveries:
			if !ok {
				return
			}
			c.processDelivery(queue, retryCh, confirms, d, handler)
		}
	}
}

func (c *Consumer) processDelivery(queue string, retryCh *amqp.Channel, confirms <-chan amqp.Confirmation, d amqp.Delivery, handler ports.EventHandler) {
	var env events.Envelope
	if err := json.Unmarshal(d.Body, &env); err != nil {
		slog.Error("malformed envelope; routing to DLQ", "queue", queue, "message_id", d.MessageId, "err", err)
		_ = d.Nack(false, false)
		return
	}

	msgCtx, cancel := context.WithTimeout(context.Background(), perMessageTimeout)
	defer cancel()

	if err := handler(msgCtx, env); err != nil {
		// Only explicit context.Canceled (pod shutdown) requeues immediately for another replica.
		if errors.Is(err, context.Canceled) {
			slog.Warn("message interrupted by shutdown; requeueing for another replica",
				"queue", queue,
				"event_id", env.EventID,
				"err", err,
			)
			_ = d.Nack(false, true)
			return
		}

		if queue == amqptopology.QueueNotificationsInApp {
			c.handleInAppError(retryCh, confirms, d, env, err)
			return
		}

		if errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("message timed out; requeueing for another replica",
				"queue", queue,
				"event_id", env.EventID,
				"err", err,
			)
			_ = d.Nack(false, true)
			return
		}

		slog.Error("message processing failed; routing to DLQ",
			"queue", queue,
			"event_id", env.EventID,
			"event_type", env.EventType,
			"err", err,
		)
		_ = d.Nack(false, false)
		return
	}

	if err := d.Ack(false); err != nil {
		slog.Error("failed to ACK message", "queue", queue, "event_id", env.EventID, "err", err)
	}
}

func (c *Consumer) handleInAppError(retryCh *amqp.Channel, confirms <-chan amqp.Confirmation, d amqp.Delivery, env events.Envelope, err error) {
	if errors.Is(err, domain.ErrPermanentFailure) {
		slog.Error("in-app notification permanent failure; routing to DLQ",
			"event_id", env.EventID,
			"event_type", env.EventType,
			"err", err,
		)
		_ = d.Nack(false, false)
		return
	}

	attempt := parseRetryAttempt(d.Headers)
	if attempt >= maxInAppRetryAttempts {
		slog.Error("in-app notification exhausted retries; routing to DLQ",
			"event_id", env.EventID,
			"attempt", attempt,
			"err", err,
		)
		_ = d.Nack(false, false)
		return
	}

	nextAttempt := attempt + 1
	if pubErr := publishToInAppRetry(retryCh, confirms, d, nextAttempt); pubErr != nil {
		slog.Error("failed to publish in-app notification to retry queue; requeueing to prevent loss",
			"event_id", env.EventID,
			"attempt", nextAttempt,
			"err", pubErr,
		)
		_ = d.Nack(false, true)
		return
	}

	slog.Warn("in-app notification transient error; scheduled delayed retry",
		"event_id", env.EventID,
		"next_attempt", nextAttempt,
		"max_attempts", maxInAppRetryAttempts,
		"err", err,
	)
	if ackErr := d.Ack(false); ackErr != nil {
		slog.Error("failed to ACK original message after retry publish", "event_id", env.EventID, "err", ackErr)
	}
}

func publishToInAppRetry(retryCh *amqp.Channel, confirms <-chan amqp.Confirmation, d amqp.Delivery, nextAttempt int) error {
	if retryCh == nil || confirms == nil {
		return errors.New("retry publish channel unavailable")
	}
	headers := make(amqp.Table, len(d.Headers)+1)
	for k, v := range d.Headers {
		headers[k] = v
	}
	headers[retryAttemptHeader] = int32(nextAttempt)

	contentType := d.ContentType
	if contentType == "" {
		contentType = "application/json"
	}

	pubCtx, cancel := context.WithTimeout(context.Background(), retryPublishTimeout)
	defer cancel()

	if err := retryCh.PublishWithContext(
		pubCtx,
		"",
		amqptopology.QueueNotificationsInAppRetry,
		false,
		false,
		amqp.Publishing{
			ContentType:  contentType,
			DeliveryMode: amqp.Persistent,
			MessageId:    d.MessageId,
			Headers:      headers,
			Body:         d.Body,
		},
	); err != nil {
		return fmt.Errorf("publish to %s: %w", amqptopology.QueueNotificationsInAppRetry, err)
	}

	select {
	case conf, ok := <-confirms:
		if !ok {
			return errors.New("retry publish confirm channel closed")
		}
		if !conf.Ack {
			return errors.New("broker nacked retry publish")
		}
		return nil
	case <-pubCtx.Done():
		return fmt.Errorf("wait for retry publish confirm: %w", pubCtx.Err())
	}
}

// parseRetryAttempt safely extracts the integer retry counter from AMQP headers across
// all numeric wire types that amqp091-go may decode (int32, int64, uint*, float64, etc.).
func parseRetryAttempt(headers amqp.Table) int {
	if len(headers) == 0 {
		return 0
	}
	raw, ok := headers[retryAttemptHeader]
	if !ok || raw == nil {
		return 0
	}
	switch v := raw.(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}
