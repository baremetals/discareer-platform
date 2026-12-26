package amqptopology

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
)

const (
	ExchangeName             = "discareer.events"
	DLXName                  = "discareer.dlx"
	QueueNotificationsOTP    = "notifications.otp"
	QueueNotificationsOTPDLQ = "notifications.otp.dlq"
	OTPMessageTTLMs          = int32(300_000) // 5 minutes — matches OTP validity window
)

// DeclareTopology idempotently creates the RabbitMQ exchange, DLX, DLQ, and OTP queue.
func DeclareTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(ExchangeName, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange: %w", err)
	}
	if err := ch.ExchangeDeclare(DLXName, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare dlx: %w", err)
	}
	if _, err := ch.QueueDeclare(QueueNotificationsOTPDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare dlq: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsOTPDLQ, QueueNotificationsOTPDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind dlq: %w", err)
	}

	args := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueNotificationsOTPDLQ,
		"x-message-ttl":             OTPMessageTTLMs,
	}
	if _, err := ch.QueueDeclare(QueueNotificationsOTP, true, false, false, false, args); err != nil {
		return fmt.Errorf("declare otp queue: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsOTP, events.EventLoginOTPRequested, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind otp queue: %w", err)
	}
	return nil
}