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
	if len(env.Trace) > 0 {
		ctx = otel.GetTextMapPropagator().Extract(ctx, events.TraceCarrier(env.Trace))
	}

	tracer := otel.Tracer("worker-service/notifications")
	ctx, span := tracer.Start(ctx, "worker.consume "+env.EventType,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("event.id", env.EventID),
			attribute.String("event.type", env.EventType),
			attribute.String("request.id", env.RequestID),
		),
	)
	defer span.End()

	switch env.EventType {
	case events.EventLoginOTPRequested:
		return h.handleLoginOTP(ctx, span, env)
	case events.EventUserRegistered:
		return h.handleWelcome(ctx, span, env)
	case events.EventLifecycleEmailRequested:
		return h.handleLifecycle(ctx, span, env)
	default:
		err := fmt.Errorf("%w: unsupported event type %q", domain.ErrPermanentFailure, env.EventType)
		span.RecordError(err)
		return err
	}
}

func (h *OTPNotificationHandler) handleLoginOTP(ctx context.Context, span trace.Span, env events.Envelope) error {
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
		FirstName:        payload.FirstName,
		OTPCode:          payload.OTPCode,
		MagicLinkURL:     payload.MagicLinkURL,
		Subject:          payload.Subject,
		ExpiresInMinutes: expiresMins,
	}

	return h.withRetries(ctx, span, env, func() error {
		return h.sender.SendLoginOTP(ctx, msg)
	})
}

func (h *OTPNotificationHandler) handleWelcome(ctx context.Context, span trace.Span, env events.Envelope) error {
	var payload events.UserRegistered
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		err = fmt.Errorf("%w: decode user registered payload: %v", domain.ErrPermanentFailure, err)
		span.RecordError(err)
		return err
	}
	if payload.Email == "" {
		err := fmt.Errorf("%w: missing email in user.registered event", domain.ErrPermanentFailure)
		span.RecordError(err)
		return err
	}
	return h.withRetries(ctx, span, env, func() error {
		return h.sender.SendWelcome(ctx, domain.WelcomeEmail{
			ToEmail:   payload.Email,
			FirstName: payload.FirstName,
		})
	})
}

func (h *OTPNotificationHandler) handleLifecycle(ctx context.Context, span trace.Span, env events.Envelope) error {
	var payload events.LifecycleEmailRequested
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		err = fmt.Errorf("%w: decode lifecycle email payload: %v", domain.ErrPermanentFailure, err)
		span.RecordError(err)
		return err
	}
	if payload.Email == "" || payload.Subject == "" {
		err := fmt.Errorf("%w: missing email or subject in lifecycle event", domain.ErrPermanentFailure)
		span.RecordError(err)
		return err
	}
	return h.withRetries(ctx, span, env, func() error {
		return h.sender.SendLifecycle(ctx, domain.LifecycleEmail{
			ToEmail:    payload.Email,
			Name:       payload.Name,
			Subject:    payload.Subject,
			Title:      payload.Title,
			Preheader:  payload.Preheader,
			BodyText:   payload.BodyText,
			ButtonURL:  payload.ButtonURL,
			ButtonText: payload.ButtonText,
		})
	})
}

func (h *OTPNotificationHandler) withRetries(ctx context.Context, span trace.Span, env events.Envelope, fn func() error) error {
	var lastErr error
	for attempt := 1; attempt <= MaxDeliveryAttempts; attempt++ {
		if err := fn(); err == nil {
			slog.Info("notification email dispatched",
				"event_id", env.EventID,
				"event_type", env.EventType,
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
			slog.Warn("email delivery attempt failed",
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
