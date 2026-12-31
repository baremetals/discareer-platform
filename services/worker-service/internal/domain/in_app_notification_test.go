package domain_test

import (
	"errors"
	"strings"
	"testing"

	"discareer.co.uk/worker-service/internal/domain"
)

func TestRenderTemplate_SinglePassAndNoDoubleExpansion(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		vars map[string]string
		want string
	}{
		{
			name: "standard placeholders",
			tmpl: "Welcome {first_name}! Your trial ends on {expiry_date}.",
			vars: map[string]string{"first_name": "Daniel", "expiry_date": "14 Jan"},
			want: "Welcome Daniel! Your trial ends on 14 Jan.",
		},
		{
			name: "no double expansion injection",
			tmpl: "Hi {first_name}, role: {role}",
			vars: map[string]string{"first_name": "{role}", "role": "ADMIN_SECRET"},
			want: "Hi {role}, role: ADMIN_SECRET",
		},
		{
			name: "missing variables preserved safely",
			tmpl: "Hello {first_name}, check {missing_key}!",
			vars: map[string]string{"first_name": "Ada"},
			want: "Hello Ada, check {missing_key}!",
		},
		{
			name: "unclosed brace and empty braces",
			tmpl: "Price {100 and {} and {first_name}",
			vars: map[string]string{"first_name": "Sam"},
			want: "Price {100 and {} and Sam",
		},
		{
			name: "nested opening brace before valid placeholder",
			tmpl: "{{first_name}}",
			vars: map[string]string{"first_name": "Ada"},
			want: "{Ada}",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := domain.RenderTemplate(tc.tmpl, tc.vars)
			if got != tc.want {
				t.Fatalf("RenderTemplate(%q) = %q, want %q", tc.tmpl, got, tc.want)
			}
		})
	}
}

func TestValidateNotificationID(t *testing.T) {
	valid := []string{"notif-123", "abc_DEF.456", "welcome-uid-1", strings.Repeat("a", 128)}
	for _, id := range valid {
		if err := domain.ValidateNotificationID(id); err != nil {
			t.Fatalf("expected valid id %q, got error %v", id, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		" leading",
		"trailing ",
		"../secret",
		"a/b",
		`a\b`,
		"a..b",
		".",
		"__reserved__",
		"bad\x00id",
		strings.Repeat("a", 129),
	}
	for _, id := range invalid {
		err := domain.ValidateNotificationID(id)
		if err == nil {
			t.Fatalf("expected error for invalid id %q", id)
		}
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %q, got %v", id, err)
		}
		var verr *domain.ValidationError
		if !errors.As(err, &verr) {
			t.Fatalf("expected pointer *domain.ValidationError for %q, got %T", id, err)
		}
	}
}

func TestSanitizeIdempotencyDocID(t *testing.T) {
	if got := domain.SanitizeIdempotencyDocID("   "); got != "" {
		t.Fatalf("expected empty doc id for whitespace, got %q", got)
	}
	if got := domain.SanitizeIdempotencyDocID("welcome-uid_123"); got != "welcome-uid_123" {
		t.Fatalf("expected unchanged safe key, got %q", got)
	}

	unsafe := domain.SanitizeIdempotencyDocID("../users/uid-1")
	if err := domain.ValidateNotificationID(unsafe); err != nil {
		t.Fatalf("sanitized doc id %q failed validation: %v", unsafe, err)
	}
	if unsafe != domain.SanitizeIdempotencyDocID("../users/uid-1") {
		t.Fatal("SanitizeIdempotencyDocID must be deterministic")
	}
	if unsafe == domain.SanitizeIdempotencyDocID("../users/uid-2") {
		t.Fatal("distinct raw keys must not collide after sanitization")
	}

	longKey := strings.Repeat("x", 200)
	sanitizedLong := domain.SanitizeIdempotencyDocID(longKey)
	if len(sanitizedLong) > domain.MaxNotificationIDRunes {
		t.Fatalf("expected length <= %d, got %d", domain.MaxNotificationIDRunes, len(sanitizedLong))
	}
	if err := domain.ValidateNotificationID(sanitizedLong); err != nil {
		t.Fatalf("sanitized long doc id failed validation: %v", err)
	}
}
