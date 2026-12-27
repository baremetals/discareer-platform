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
	"discareer.co.uk/worker-service/internal/ports"
)

const (
	prefetchCount     = 1
	perMessageTimeout = 15 * time.Second
)

var consumedQueues = []string{
	amqptopology.QueueNotificationsOTP,
	amqptopology.QueueNotificationsEmails,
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
			c.processDelivery(d, handler)
		}
	}
}

func (c *Consumer) processDelivery(d amqp.Delivery, handler ports.EventHandler) {
	var env events.Envelope
	if err := json.Unmarshal(d.Body, &env); err != nil {
		slog.Error("malformed envelope; routing to DLQ", "message_id", d.MessageId, "err", err)
		_ = d.Nack(false, false)
		return
	}

	msgCtx, cancel := context.WithTimeout(context.Background(), perMessageTimeout)
	defer cancel()

	if err := handler(msgCtx, env); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("message interrupted; requeueing for another replica", "event_id", env.EventID, "err", err)
			_ = d.Nack(false, true)
			return
		}
		slog.Error("message processing failed; routing to DLQ",
			"event_id", env.EventID,
			"event_type", env.EventType,
			"err", err,
		)
		_ = d.Nack(false, false)
		return
	}

	if err := d.Ack(false); err != nil {
		slog.Error("failed to ACK message", "event_id", env.EventID, "err", err)
	}
}
