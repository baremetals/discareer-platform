package ports

import (
	"context"

	"discareer.co.uk/events"
	"discareer.co.uk/worker-service/internal/domain"
)

type EmailSender interface {
	SendLoginOTP(ctx context.Context, email domain.OTPEmail) error
	SendWelcome(ctx context.Context, email domain.WelcomeEmail) error
	SendLifecycle(ctx context.Context, email domain.LifecycleEmail) error
}

type EventHandler func(ctx context.Context, env events.Envelope) error

type EventConsumer interface {
	Start(ctx context.Context, handler EventHandler) error
	Ping(ctx context.Context) error
	Close() error
}
