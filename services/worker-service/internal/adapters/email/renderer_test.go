package emailadapter_test

import (
	"strings"
	"testing"

	emailadapter "discareer.co.uk/worker-service/internal/adapters/email"
	"discareer.co.uk/worker-service/internal/domain"
)

func TestRenderer_AllBrandedTemplatesAndXSSSafety(t *testing.T) {
	r, err := emailadapter.NewRenderer()
	if err != nil {
		t.Fatalf("new renderer: %v", err)
	}

	otpHTML, err := r.RenderOTP(domain.OTPEmail{
		ToEmail:      "daniel@discareer.co.uk",
		FirstName:    "Daniel<script>",
		OTPCode:      "654321",
		MagicLinkURL: "https://discareer.co.uk/verify-magic-link?code=654321",
	})
	if err != nil {
		t.Fatalf("render otp: %v", err)
	}
	if !strings.Contains(otpHTML, "654321") || !strings.Contains(otpHTML, "Daniel&lt;script&gt;") {
		t.Fatalf("expected OTP code and escaped name in rendered OTP HTML")
	}
	if strings.Contains(otpHTML, "<script>") {
		t.Fatalf("unescaped script tag leaked into OTP HTML")
	}

	welcomeHTML, err := r.RenderWelcome(domain.WelcomeEmail{
		ToEmail:   "daniel@discareer.co.uk",
		FirstName: "Daniel",
	})
	if err != nil || !strings.Contains(welcomeHTML, "Daniel") {
		t.Fatalf("render welcome failed: err=%v", err)
	}

	lifeHTML, err := r.RenderLifecycle(domain.LifecycleEmail{
		ToEmail:    "daniel@discareer.co.uk",
		Name:       "Daniel",
		Title:      "Restore your account",
		Preheader:  "Your restore code is inside",
		BodyText:   "Use code 112233 to restore your account.",
		ButtonURL:  "https://discareer.co.uk/restore",
		ButtonText: "Restore Account",
	})
	if err != nil || !strings.Contains(lifeHTML, "Restore your account") || !strings.Contains(lifeHTML, "112233") {
		t.Fatalf("render lifecycle failed: err=%v", err)
	}
}
