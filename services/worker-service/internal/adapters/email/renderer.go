package emailadapter

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"strings"

	"discareer.co.uk/worker-service/internal/domain"
)

//go:embed templates/*.html
var templateFS embed.FS

type Renderer struct {
	templates *template.Template
}

func NewRenderer() (*Renderer, error) {
	tmpl, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse embedded email templates: %w", err)
	}
	return &Renderer{templates: tmpl}, nil
}

func safeName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "there"
	}
	return trimmed
}

func safeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		return trimmed
	}
	return "https://discareer.co.uk"
}

func (r *Renderer) RenderOTP(email domain.OTPEmail) (string, error) {
	var buf bytes.Buffer
	err := r.templates.ExecuteTemplate(&buf, "otp_magic_link.html", struct {
		Name    string
		URL     string
		OTPCode string
	}{
		Name:    safeName(email.FirstName),
		URL:     safeURL(email.MagicLinkURL),
		OTPCode: email.OTPCode,
	})
	if err != nil {
		return "", fmt.Errorf("render otp_magic_link.html: %w", err)
	}
	return buf.String(), nil
}

func (r *Renderer) RenderWelcome(email domain.WelcomeEmail) (string, error) {
	var buf bytes.Buffer
	err := r.templates.ExecuteTemplate(&buf, "welcome_dark.html", struct {
		Name string
	}{
		Name: safeName(email.FirstName),
	})
	if err != nil {
		return "", fmt.Errorf("render welcome_dark.html: %w", err)
	}
	return buf.String(), nil
}

func (r *Renderer) RenderLifecycle(email domain.LifecycleEmail) (string, error) {
	var buf bytes.Buffer
	err := r.templates.ExecuteTemplate(&buf, "lifecycle_email.html", struct {
		Title      string
		Preheader  string
		Name       string
		BodyText   string
		ButtonURL  string
		ButtonText string
	}{
		Title:      email.Title,
		Preheader:  email.Preheader,
		Name:       safeName(email.Name),
		BodyText:   email.BodyText,
		ButtonURL:  safeURL(email.ButtonURL),
		ButtonText: email.ButtonText,
	})
	if err != nil {
		return "", fmt.Errorf("render lifecycle_email.html: %w", err)
	}
	return buf.String(), nil
}
