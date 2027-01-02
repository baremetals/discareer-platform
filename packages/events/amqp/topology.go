package amqptopology

import (
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"

	"discareer.co.uk/events"
)

const (
	ExchangeName                    = "discareer.events"
	DLXName                         = "discareer.dlx"
	QueueNotificationsOTP           = "notifications.otp"
	QueueNotificationsOTPDLQ        = "notifications.otp.dlq"
	QueueNotificationsEmails        = "notifications.emails"
	QueueNotificationsEmailsDLQ     = "notifications.emails.dlq"
	QueueNotificationsInApp         = "notifications.in_app"
	QueueNotificationsInAppRetry    = "notifications.in_app.retry"
	QueueNotificationsInAppDLQ      = "notifications.in_app.dlq"
	QueueAIJobs                     = "ai.jobs"
	QueueAIJobsRetry                = "ai.jobs.retry"
	QueueAIJobsDLQ                  = "ai.jobs.dlq"
	QueueCoreAPICompletionEvents    = "core-api.completion-events"
	QueueCoreAPICompletionEventsDLQ = "core-api.completion-events.dlq"
	OTPMessageTTLMs                 = int32(300_000)   // 5 minutes — matches OTP validity window
	AIJobMessageTTLMs               = int32(3_600_000) // 1 hour — bounded retention for async AI jobs
	AIJobRetryDelayTTLMs            = int32(5_000)     // 5 seconds — non-blocking delayed retry
	InAppRetryDelayTTLMs            = int32(5_000)     // 5 seconds — non-blocking delayed retry
)

const (
	QueueAssessmentAIResults           = "assessment-service.ai-results"
	QueueAssessmentAIResultsRetry      = "assessment-service.ai-results.retry"
	QueueAssessmentAIResultsDLQ        = "assessment-service.ai-results.dlq"
	AssessmentAIResultsRetryDelayTTLMs = int32(5_000) // 5 seconds — non-blocking delayed retry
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

	// 3. Async AI jobs queue (1h retention + DLQ) + 5s non-blocking delay retry queue
	if _, err := ch.QueueDeclare(QueueAIJobsDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare ai jobs dlq: %w", err)
	}
	if err := ch.QueueBind(QueueAIJobsDLQ, QueueAIJobsDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind ai jobs dlq: %w", err)
	}
	aiJobArgs := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueAIJobsDLQ,
		"x-message-ttl":             AIJobMessageTTLMs,
	}
	if _, err := ch.QueueDeclare(QueueAIJobs, true, false, false, false, aiJobArgs); err != nil {
		return fmt.Errorf("declare ai jobs queue: %w", err)
	}
	if err := ch.QueueBind(QueueAIJobs, events.EventAIJobRequested, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind ai jobs queue: %w", err)
	}

	// Delay queue (no active consumer): published via AMQP default exchange ("") rk="ai.jobs.retry",
	// expires after 5s and routes back into discareer.events with rk="ai.job.requested".
	aiRetryArgs := amqp.Table{
		"x-dead-letter-exchange":    ExchangeName,
		"x-dead-letter-routing-key": events.EventAIJobRequested,
		"x-message-ttl":             AIJobRetryDelayTTLMs,
	}
	if _, err := ch.QueueDeclare(QueueAIJobsRetry, true, false, false, false, aiRetryArgs); err != nil {
		return fmt.Errorf("declare ai jobs retry queue: %w", err)
	}

	// 4. core-api completion projection queue (+ DLQ)
	if _, err := ch.QueueDeclare(QueueCoreAPICompletionEventsDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare completion events dlq: %w", err)
	}
	if err := ch.QueueBind(QueueCoreAPICompletionEventsDLQ, QueueCoreAPICompletionEventsDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind completion events dlq: %w", err)
	}
	completionArgs := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueCoreAPICompletionEventsDLQ,
	}
	if _, err := ch.QueueDeclare(QueueCoreAPICompletionEvents, true, false, false, false, completionArgs); err != nil {
		return fmt.Errorf("declare completion events queue: %w", err)
	}
	if err := ch.QueueBind(QueueCoreAPICompletionEvents, events.EventUserCompletionUpdated, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind completion events queue: %w", err)
	}

	// 5. In-app Firestore notifications queue (+ default-exchange delayed retry + DLQ)
	if _, err := ch.QueueDeclare(QueueNotificationsInAppDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare in_app dlq: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsInAppDLQ, QueueNotificationsInAppDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind in_app dlq: %w", err)
	}
	inAppArgs := amqp.Table{
		"x-dead-letter-exchange":    DLXName,
		"x-dead-letter-routing-key": QueueNotificationsInAppDLQ,
	}
	if _, err := ch.QueueDeclare(QueueNotificationsInApp, true, false, false, false, inAppArgs); err != nil {
		return fmt.Errorf("declare in_app queue: %w", err)
	}
	if err := ch.QueueBind(QueueNotificationsInApp, events.EventInAppNotificationRequested, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind in_app queue: %w", err)
	}
	inAppRetryArgs := amqp.Table{
		"x-message-ttl":             InAppRetryDelayTTLMs,
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": QueueNotificationsInApp,
	}
	if _, err := ch.QueueDeclare(QueueNotificationsInAppRetry, true, false, false, false, inAppRetryArgs); err != nil {
		return fmt.Errorf("declare in_app retry queue: %w", err)
	}

	// 6. assessment-service async AI results queue (+ 5s default-exchange delayed retry + DLQ)
	if _, err := ch.QueueDeclare(QueueAssessmentAIResultsDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare assessment ai results dlq: %w", err)
	}
	if err := ch.QueueBind(QueueAssessmentAIResultsDLQ, QueueAssessmentAIResultsDLQ, DLXName, false, nil); err != nil {
		return fmt.Errorf("bind assessment ai results dlq: %w", err)
	}
	if _, err := ch.QueueDeclare(QueueAssessmentAIResults, true, false, false, false, amqp.Table{
		"x-dead-letter-exchange": DLXName, "x-dead-letter-routing-key": QueueAssessmentAIResultsDLQ,
	}); err != nil {
		return fmt.Errorf("declare assessment ai results queue: %w", err)
	}
	for _, key := range []string{events.AIJobCompletedRoutingKey("assessment-service"), events.AIJobFailedRoutingKey("assessment-service")} {
		if err := ch.QueueBind(QueueAssessmentAIResults, key, ExchangeName, false, nil); err != nil {
			return fmt.Errorf("bind assessment ai results queue (%s): %w", key, err)
		}
	}
	if _, err := ch.QueueDeclare(QueueAssessmentAIResultsRetry, true, false, false, false, amqp.Table{
		"x-message-ttl": AssessmentAIResultsRetryDelayTTLMs, "x-dead-letter-exchange": "", "x-dead-letter-routing-key": QueueAssessmentAIResults,
	}); err != nil {
		return fmt.Errorf("declare assessment ai results retry queue: %w", err)
	}

	return nil
}
