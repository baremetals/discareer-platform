package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/domain"
	"discareer.co.uk/worker-service/internal/ports"
)

const MaxDeliveryAttempts = 3

type OTPNotificationHandler struct {
	sender       ports.EmailSender
	retryBackoff time.Duration
	nowFn        func() time.Time
}

func NewOTPNotificationHandler(sender ports.EmailSender) *OTPNotificationHandler {
	return &OTPNotificationHandler{
		sender:       sender,
		retryBackoff: 250 * time.Millisecond,
		nowFn:        func() time.Time { return time.Now().UTC() },
	}
}

func (h *OTPNotificationHandler) WithRetryBackoff(d time.Duration) *OTPNotificationHandler {
	h.retryBackoff = d
	return h
}

func (h *OTPNotificationHandler) Handle(ctx context.Context, env events.Envelope) error {
	// Extract broker-agnostic W3C traceparent from Envelope.Trace
	if len(env.Trace) > 0 {
		ctx = otel.GetTextMapPropagator().Extract(ctx, events.TraceCarrier(env.Trace))
	}

	tracer := otel.Tracer("worker-service/otp")
	ctx, span := tracer.Start(ctx, "worker.consume "+env.EventType,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("event.id", env.EventID),
			attribute.String("event.type", env.EventType),
			attribute.String("request.id", env.RequestID),
		),
	)
	defer span.End()

	if env.EventType != events.EventLoginOTPRequested {
		err := fmt.Errorf("%w: unsupported event type %q", domain.ErrPermanentFailure, env.EventType)
		span.RecordError(err)
		return err
	}

	var payload events.LoginOTPRequested
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		err = fmt.Errorf("%w: decode login otp payload: %v", domain.ErrPermanentFailure, err)
		span.RecordError(err)
		return err
	}
	if payload.Email == "" || payload.OTPCode == "" {
		err := fmt.Errorf("%w: missing email or otpCode", domain.ErrPermanentFailure)
		span.RecordError(err)
		return err
	}

	// Never email an OTP whose validity window has already elapsed
	if payload.ExpiresInSeconds > 0 && !env.OccurredAt.IsZero() {
		expiresAt := env.OccurredAt.Add(time.Duration(payload.ExpiresInSeconds) * time.Second)
		if h.nowFn().After(expiresAt) {
			slog.Warn("dropping expired login OTP event",
				"event_id", env.EventID,
				"request_id", env.RequestID,
				"trace_id", span.SpanContext().TraceID().String(),
			)
			return nil
		}
	}

	expiresMins := payload.ExpiresInSeconds / 60
	if expiresMins <= 0 {
		expiresMins = 5
	}
	msg := domain.OTPEmail{
		ToEmail:          payload.Email,
		OTPCode:          payload.OTPCode,
		ExpiresInMinutes: expiresMins,
	}

	var lastErr error
	for attempt := 1; attempt <= MaxDeliveryAttempts; attempt++ {
		if err := h.sender.SendLoginOTP(ctx, msg); err == nil {
			slog.Info("login OTP email dispatched",
				"event_id", env.EventID,
				"email", payload.Email,
				"attempt", attempt,
				"request_id", env.RequestID,
				"trace_id", span.SpanContext().TraceID().String(),
			)
			return nil
		} else {
			lastErr = err
			if errors.Is(err, domain.ErrPermanentFailure) {
				span.RecordError(err)
				return err
			}
			slog.Warn("OTP email delivery attempt failed",
				"event_id", env.EventID,
				"attempt", attempt,
				"max_attempts", MaxDeliveryAttempts,
				"err", err,
			)
			if attempt < MaxDeliveryAttempts {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(h.retryBackoff * time.Duration(attempt)):
				}
			}
		}
	}

	err := fmt.Errorf("%w: exhausted %d attempts: %v", domain.ErrPermanentFailure, MaxDeliveryAttempts, lastErr)
	span.RecordError(err)
	return err
}
