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
	// Sequential per-pod processing: prefetch 1 ensures fair distribution across replicas.
	prefetchCount     = 1
	perMessageTimeout = 15 * time.Second
)

type Consumer struct {
	amqpURL     string
	consumerTag string

	mu   sync.Mutex
	conn *amqp.Connection
	ch   *amqp.Channel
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

func (c *Consumer) connect() (*amqp.Connection, *amqp.Channel, error) {
	conn, err := amqp.Dial(c.amqpURL)
	if err != nil {
		return nil, nil, fmt.Errorf("dial rabbitmq: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("open channel: %w", err)
	}
	if err := amqptopology.DeclareTopology(ch); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, err
	}
	if err := ch.Qos(prefetchCount, 0, false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("set qos: %w", err)
	}

	c.mu.Lock()
	c.conn = conn
	c.ch = ch
	c.mu.Unlock()
	return conn, ch, nil
}

func (c *Consumer) Ping(_ context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || c.conn.IsClosed() || c.ch == nil || c.ch.IsClosed() {
		return errors.New("rabbitmq consumer disconnected")
	}
	return nil
}

func (c *Consumer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var errs []error
	if c.ch != nil {
		errs = append(errs, c.ch.Close())
		c.ch = nil
	}
	if c.conn != nil {
		errs = append(errs, c.conn.Close())
		c.conn = nil
	}
	return errors.Join(errs...)
}

// Start runs a resilient auto-reconnecting consume loop until ctx is cancelled.
func (c *Consumer) Start(ctx context.Context, handler ports.EventHandler) error {
	for {
		if ctx.Err() != nil {
			return nil
		}

		conn, ch, err := c.connect()
		if err != nil {
			slog.Error("rabbitmq consumer connect failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}

		deliveries, err := ch.Consume(
			amqptopology.QueueNotificationsOTP,
			c.consumerTag,
			false, // manual ACK/NACK
			false,
			false,
			false,
			nil,
		)
		if err != nil {
			slog.Error("failed to register consumer; reconnecting", "err", err)
			_ = c.Close()
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}

		slog.Info("worker-service consuming queue", "queue", amqptopology.QueueNotificationsOTP, "consumer_tag", c.consumerTag)
		c.consumeLoop(ctx, ch, deliveries, handler)

		_ = ch.Close()
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("rabbitmq channel closed; reconnecting in 2s")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *Consumer) consumeLoop(ctx context.Context, ch *amqp.Channel, deliveries <-chan amqp.Delivery, handler ports.EventHandler) {
	for {
		select {
		case <-ctx.Done():
			// Stop receiving new deliveries so any already-delivered message drains cleanly.
			_ = ch.Cancel(c.consumerTag, false)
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

	// Detached from shutdown ctx so an in-flight OTP finishes cleanly during rolling deploys.
	msgCtx, cancel := context.WithTimeout(context.Background(), perMessageTimeout)
	defer cancel()

	if err := handler(msgCtx, env); err != nil {
		// If aborted due to context cancellation/deadline, requeue for another pod instead of DLQ.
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
