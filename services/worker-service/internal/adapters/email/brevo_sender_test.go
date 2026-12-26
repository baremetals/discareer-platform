package emailadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	emailadapter "discareer.co.uk/worker-service/internal/adapters/email"
	"discareer.co.uk/worker-service/internal/domain"
)

func TestBrevoSender_SuccessAndHeaders(t *testing.T) {
	var gotAPIKey string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"messageId":"<abc@brevo>"}`))
	}))
	defer srv.Close()

	sender, err := emailadapter.NewBrevoSender(emailadapter.BrevoConfig{
		APIKey:    "test-brevo-key",
		FromEmail: "no-reply@discareer.co.uk",
		FromName:  "discareer",
		Endpoint:  srv.URL,
	})
	if err != nil {
		t.Fatalf("new brevo sender: %v", err)
	}

	err = sender.SendLoginOTP(context.Background(), domain.OTPEmail{
		ToEmail:          "daniel@discareer.co.uk",
		OTPCode:          "123456",
		ExpiresInMinutes: 5,
	})
	if err != nil {
		t.Fatalf("expected nil error on 201, got %v", err)
	}
	if gotAPIKey != "test-brevo-key" {
		t.Fatalf("expected api-key header 'test-brevo-key', got %q", gotAPIKey)
	}
	if gotBody["subject"] != "Sign in to discareer" {
		t.Fatalf("unexpected subject: %v", gotBody["subject"])
	}
}

func TestBrevoSender_ErrorClassification(t *testing.T) {
	cases := []struct {
		name       string
		statusCode int
		wantErr    error
	}{
		{"rate_limit_429_is_transient", http.StatusTooManyRequests, domain.ErrTransientFailure},
		{"server_500_is_transient", http.StatusInternalServerError, domain.ErrTransientFailure},
		{"unauthorized_401_is_permanent", http.StatusUnauthorized, domain.ErrPermanentFailure},
		{"bad_request_400_is_permanent", http.StatusBadRequest, domain.ErrPermanentFailure},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.statusCode)
			}))
			defer srv.Close()

			sender, _ := emailadapter.NewBrevoSender(emailadapter.BrevoConfig{
				APIKey:    "k",
				FromEmail: "no-reply@discareer.co.uk",
				Endpoint:  srv.URL,
			})

			err := sender.SendLoginOTP(context.Background(), domain.OTPEmail{
				ToEmail: "user@example.com", OTPCode: "123456", ExpiresInMinutes: 5,
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("status %d: expected %v, got %v", tc.statusCode, tc.wantErr, err)
			}
		})
	}
}
