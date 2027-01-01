package domain_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"discareer.co.uk/telemetry-service/internal/domain"
)

func TestClientLogInput_ValidationBoundaries(t *testing.T) {
	validBase := func() domain.ClientLogInput {
		return domain.ClientLogInput{
			Level:       "error",
			Platform:    "ios",
			Environment: strings.Repeat("a", 32),
			AppVersion:  strings.Repeat("1", 32),
			BuildNumber: strings.Repeat("2", 32),
			OSVersion:   strings.Repeat("3", 64),
			ErrorType:   strings.Repeat("e", 120),
			Message:     strings.Repeat("m", 1000),
			Stack:       strings.Repeat("s", 4000),
			Endpoint:    strings.Repeat("p", 120),
			Screen:      strings.Repeat("c", 120),
		}
	}

	ok := validBase()
	if err := ok.NormalizeAndValidate(); err != nil {
		t.Fatalf("expected max-boundary input valid, got %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*domain.ClientLogInput)
	}{
		{"empty message", func(c *domain.ClientLogInput) { c.Message = "" }},
		{"message > 1000", func(c *domain.ClientLogInput) { c.Message = strings.Repeat("m", 1001) }},
		{"invalid level", func(c *domain.ClientLogInput) { c.Level = "debug" }},
		{"invalid platform", func(c *domain.ClientLogInput) { c.Platform = "windows" }},
		{"environment > 32", func(c *domain.ClientLogInput) { c.Environment = strings.Repeat("a", 33) }},
		{"appVersion > 32", func(c *domain.ClientLogInput) { c.AppVersion = strings.Repeat("a", 33) }},
		{"buildNumber > 32", func(c *domain.ClientLogInput) { c.BuildNumber = strings.Repeat("a", 33) }},
		{"osVersion > 64", func(c *domain.ClientLogInput) { c.OSVersion = strings.Repeat("a", 65) }},
		{"errorType > 120", func(c *domain.ClientLogInput) { c.ErrorType = strings.Repeat("a", 121) }},
		{"endpoint > 120", func(c *domain.ClientLogInput) { c.Endpoint = strings.Repeat("a", 121) }},
		{"screen > 120", func(c *domain.ClientLogInput) { c.Screen = strings.Repeat("a", 121) }},
		{"stack > 4000", func(c *domain.ClientLogInput) { c.Stack = strings.Repeat("s", 4001) }},
		{"context > 20 keys", func(c *domain.ClientLogInput) {
			m := make(map[string]any, 21)
			for i := 0; i < 21; i++ {
				m[fmt.Sprintf("k%d", i)] = i
			}
			c.Context = m
		}},
		{"context > 2048 bytes", func(c *domain.ClientLogInput) {
			c.Context = map[string]any{"blob": strings.Repeat("x", 2045)}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validBase()
			tc.mutate(&in)
			if err := in.NormalizeAndValidate(); !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("expected ErrValidation for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestClientLogInput_FullFieldScrubbingAndUnconditionalDepthCap(t *testing.T) {
	// Deeply nested context (depth 10 > MaxScrubDepth 8)
	deep := map[string]any{"leaf": "should_be_redacted"}
	for i := 0; i < 10; i++ {
		deep = map[string]any{"nested": deep}
	}

	in := domain.ClientLogInput{
		Level:     "error",
		Platform:  "web",
		ErrorType: "AuthError Bearer eyJhbGciOi.secret.sig",
		Message:   "Failed for alice@discareer.co.uk with password=supersecret and Bearer tok123",
		Stack:     "at login(otp=654321, api_key=abc123)",
		Endpoint:  "/api/identity/auth?token=leaked&email=alice@discareer.co.uk#frag",
		Screen:    "LoginScreen alice@discareer.co.uk",
		UserID:    "alice@discareer.co.uk",
		HasUserID: true,
		Context: map[string]any{
			"authorization": "Bearer xyz",
			"email":         "alice@discareer.co.uk",
			"cv_text":       "private resume",
			"deep":          deep,
		},
	}

	// 1. Non-production mode: secrets scrubbed, endpoint query stripped, depth>8 unconditionally redacted, emails kept
	dev := in.Scrub("development")
	if strings.Contains(dev.Message, "supersecret") || strings.Contains(dev.Message, "tok123") {
		t.Fatalf("dev mode failed to redact secrets in message: %s", dev.Message)
	}
	if strings.Contains(dev.Endpoint, "leaked") || strings.Contains(dev.Endpoint, "?") || dev.Endpoint != "/api/identity/auth" {
		t.Fatalf("expected endpoint query stripped, got %q", dev.Endpoint)
	}
	if strings.Contains(dev.ErrorType, "eyJhbGciOi") {
		t.Fatalf("expected Bearer token redacted in errorType, got %q", dev.ErrorType)
	}
	if dev.Context["authorization"] != "[REDACTED]" {
		t.Fatalf("expected authorization key redacted in dev mode, got %v", dev.Context["authorization"])
	}
	if !containsRedactedAtDepth(dev.Context["deep"]) {
		t.Fatalf("expected unconditional [REDACTED] beyond depth 8 in dev mode")
	}

	// 2. Production mode: ALL PII also scrubbed across every field
	prod := in.Scrub("production")
	for field, val := range map[string]string{
		"message": prod.Message,
		"stack":   prod.Stack,
		"screen":  prod.Screen,
		"userId":  fmt.Sprint(prod.UserID),
	} {
		if strings.Contains(val, "alice@discareer.co.uk") || strings.Contains(val, "654321") {
			t.Fatalf("prod mode leaked PII in %s: %q", field, val)
		}
	}
	if prod.Context["email"] != "[REDACTED]" || prod.Context["cv_text"] != "[REDACTED]" {
		t.Fatalf("prod mode failed to redact PII context keys: %+v", prod.Context)
	}
}

func containsRedactedAtDepth(v any) bool {
	cur := v
	for i := 0; i < 12; i++ {
		if s, ok := cur.(string); ok && s == "[REDACTED]" {
			return true
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur = m["nested"]
	}
	return false
}
