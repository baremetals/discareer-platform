package emailadapter

import (
	"context"
	"log/slog"

	"discareer.co.uk/worker-service/internal/domain"
)

type ConsoleSender struct {
	logDevOTP bool
}

func NewConsoleSender(logDevOTP bool) *ConsoleSender {
	return &ConsoleSender{logDevOTP: logDevOTP}
}

func (s *ConsoleSender) SendLoginOTP(_ context.Context, email domain.OTPEmail) error {
	if s.logDevOTP {
		slog.Info("[console-email] sending login OTP (dev only)",
			"to", email.ToEmail,
			"otp_code", email.OTPCode,
			"expires_in_minutes", email.ExpiresInMinutes,
		)
		return nil
	}
	slog.Info("[console-email] sending login OTP",
		"to", email.ToEmail,
		"expires_in_minutes", email.ExpiresInMinutes,
	)
	return nil
}
