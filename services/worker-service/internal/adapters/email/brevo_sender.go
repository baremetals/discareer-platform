package emailadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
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
	Endpoint  string // Optional override for tests; defaults to Brevo v3 API
}

type BrevoSender struct {
	cfg        BrevoConfig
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
	return &BrevoSender{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (s *BrevoSender) SendLoginOTP(ctx context.Context, email domain.OTPEmail) error {
	escapedCode := html.EscapeString(email.OTPCode)
	textContent := fmt.Sprintf(
		"Your discareer login verification code is: %s\n\nThis code expires in %d minutes.",
		email.OTPCode, email.ExpiresInMinutes,
	)
	htmlContent := fmt.Sprintf(
		"<p>Your <strong>discareer</strong> login verification code is:</p>"+
			"<h2 style=\"letter-spacing:4px;\">%s</h2>"+
			"<p>This code expires in %d minutes.</p>",
		escapedCode, email.ExpiresInMinutes,
	)

	payload := map[string]any{
		"sender": map[string]string{
			"name":  s.cfg.FromName,
			"email": s.cfg.FromEmail,
		},
		"to": []map[string]string{
			{"email": email.ToEmail},
		},
		"subject":     "Sign in to discareer",
		"htmlContent": htmlContent,
		"textContent": textContent,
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
