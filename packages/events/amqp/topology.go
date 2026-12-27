package amqptopology

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
)

const (
	ExchangeName                = "discareer.events"
	DLXName                     = "discareer.dlx"
	QueueNotificationsOTP       = "notifications.otp"
	QueueNotificationsOTPDLQ    = "notifications.otp.dlq"
	QueueNotificationsEmails    = "notifications.emails"
	QueueNotificationsEmailsDLQ = "notifications.emails.dlq"
	OTPMessageTTLMs             = int32(300_000) // 5 minutes — matches OTP validity window
)

// DeclareTopology idempotently creates exchanges, queues, bindings, and DLQs.
func DeclareTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(ExchangeName, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange: %w", err)
	}
	if err := ch.ExchangeDeclare(DLXName, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare dlx: %w", err)
	}

	// 1. Time-sensitive OTP queue (5-min TTL + DLQ)
	if _, err := ch.QueueDeclare(QueueNotificationsOTPDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare otp dlq: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsOTPDLQ, QueueNotificationsOTPDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind otp dlq: %w", err)
	}
	otpArgs := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueNotificationsOTPDLQ,
		"x-message-ttl":             OTPMessageTTLMs,
	}
	if _, err := ch.QueueDeclare(QueueNotificationsOTP, true, false, false, false, otpArgs); err != nil {
		return fmt.Errorf("declare otp queue: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsOTP, events.EventLoginOTPRequested, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind otp queue: %w", err)
	}

	// 2. General transactional emails queue (Welcome, Lifecycle — no 5-min TTL + own DLQ)
	if _, err := ch.QueueDeclare(QueueNotificationsEmailsDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare emails dlq: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsEmailsDLQ, QueueNotificationsEmailsDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind emails dlq: %w", err)
	}
	emailArgs := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueNotificationsEmailsDLQ,
	}
	if _, err := ch.QueueDeclare(QueueNotificationsEmails, true, false, false, false, emailArgs); err != nil {
		return fmt.Errorf("declare emails queue: %w", err)
	}
	for _, key := range []string{events.EventUserRegistered, events.EventLifecycleEmailRequested} {
		if err := ch.QueueBind(QueueNotificationsEmails, key, ExchangeName, false, nil); err != nil {
			return fmt.Errorf("bind emails queue (%s): %w", key, err)
		}
	}
	return nil
}
