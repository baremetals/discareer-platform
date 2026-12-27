package emailadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"discareer.co.uk/worker-service/internal/domain"
)

const defaultBrevoURL = "https://api.brevo.com/v3/smtp/email"

type BrevoConfig struct {
	APIKey    string
	FromEmail string
	FromName  string
	Endpoint  string
}

type BrevoSender struct {
	cfg        BrevoConfig
	renderer   *Renderer
	httpClient *http.Client
}

func NewBrevoSender(cfg BrevoConfig) (*BrevoSender, error) {
	if cfg.APIKey == "" || cfg.FromEmail == "" {
		return nil, fmt.Errorf("BREVO_API_KEY and EMAIL_FROM_EMAIL are required for brevo provider")
	}
	if cfg.FromName == "" {
		cfg.FromName = "discareer"
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = defaultBrevoURL
	}
	renderer, err := NewRenderer()
	if err != nil {
		return nil, err
	}
	return &BrevoSender{
		cfg:        cfg,
		renderer:   renderer,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (s *BrevoSender) SendLoginOTP(ctx context.Context, email domain.OTPEmail) error {
	htmlBody, err := s.renderer.RenderOTP(email)
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrPermanentFailure, err)
	}
	subject := email.Subject
	if subject == "" {
		subject = "Sign in to discareer"
	}
	textBody := fmt.Sprintf(
		"Your discareer login verification code is: %s\n\nThis code expires in %d minutes.",
		email.OTPCode, email.ExpiresInMinutes,
	)
	return s.send(ctx, email.ToEmail, email.FirstName, subject, htmlBody, textBody)
}

func (s *BrevoSender) SendWelcome(ctx context.Context, email domain.WelcomeEmail) error {
	htmlBody, err := s.renderer.RenderWelcome(email)
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrPermanentFailure, err)
	}
	textBody := fmt.Sprintf("Welcome to discareer, %s!", safeName(email.FirstName))
	return s.send(ctx, email.ToEmail, email.FirstName, "Welcome to discareer", htmlBody, textBody)
}

func (s *BrevoSender) SendLifecycle(ctx context.Context, email domain.LifecycleEmail) error {
	htmlBody, err := s.renderer.RenderLifecycle(email)
	if err != nil {
		return fmt.Errorf("%w: %v", domain.ErrPermanentFailure, err)
	}
	return s.send(ctx, email.ToEmail, email.Name, email.Subject, htmlBody, email.BodyText)
}

func (s *BrevoSender) send(ctx context.Context, toEmail, toName, subject, htmlBody, textBody string) error {
	recipient := map[string]string{"email": toEmail}
	if toName != "" {
		recipient["name"] = toName
	}

	payload := map[string]any{
		"sender": map[string]string{
			"name":  s.cfg.FromName,
			"email": s.cfg.FromEmail,
		},
		"to":          []map[string]string{recipient},
		"subject":     subject,
		"htmlContent": htmlBody,
		"textContent": textBody,
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: marshal brevo payload: %v", domain.ErrPermanentFailure, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("%w: create brevo request: %v", domain.ErrPermanentFailure, err)
	}
	req.Header.Set("accept", "application/json")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("api-key", s.cfg.APIKey)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: brevo network error: %v", domain.ErrTransientFailure, err)
	}
	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	slog.Error("brevo api rejected request", "status_code", resp.StatusCode)
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return fmt.Errorf("%w: brevo status %d", domain.ErrTransientFailure, resp.StatusCode)
	}
	return fmt.Errorf("%w: brevo status %d", domain.ErrPermanentFailure, resp.StatusCode)
}
