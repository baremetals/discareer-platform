package firebaseadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"google.golang.org/api/option"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/core-api/internal/ports"
)

type IdentityProvider struct {
	authClient *auth.Client
	webAPIKey  string
	domainURL  string
	httpClient *http.Client
}

func NewIdentityProvider(ctx context.Context, adminKeyJSON, webAPIKey, domainURL string) (*IdentityProvider, error) {
	app, err := firebase.NewApp(ctx, nil, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(adminKeyJSON)))
	if err != nil {
		return nil, fmt.Errorf("init firebase app: %w", err)
	}
	authClient, err := app.Auth(ctx)
	if err != nil {
		return nil, fmt.Errorf("init firebase auth client: %w", err)
	}
	if strings.TrimSpace(domainURL) == "" {
		domainURL = "https://discareer.co.uk"
	}
	return &IdentityProvider{
		authClient: authClient,
		webAPIKey:  webAPIKey,
		domainURL:  strings.TrimRight(domainURL, "/"),
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}, nil
}

func (p *IdentityProvider) GenerateEmailSignInLink(ctx context.Context, email, appType, code string) (string, error) {
	endpoint := "finish-signup"
	if strings.EqualFold(strings.TrimSpace(appType), "web") {
		endpoint = "verify-magic-link"
	}
	settings := &auth.ActionCodeSettings{
		URL: fmt.Sprintf("%s/%s?code=%s", p.domainURL, endpoint, code),
	}
	link, err := p.authClient.EmailSignInLink(ctx, email, settings)
	if err != nil {
		return "", fmt.Errorf("generate firebase email sign-in link: %w", err)
	}
	return link, nil
}

func (p *IdentityProvider) VerifyIDToken(ctx context.Context, idToken string) (*ports.VerifiedIdentity, error) {
	token, err := p.authClient.VerifyIDToken(ctx, strings.TrimSpace(idToken))
	if err != nil {
		return nil, fmt.Errorf("%w: verify firebase token", domain.ErrUnauthorized)
	}

	email, _ := token.Claims["email"].(string)
	emailVerified, _ := token.Claims["email_verified"].(bool)
	provider := token.Firebase.SignInProvider

	return &ports.VerifiedIdentity{
		UID:           token.UID,
		Email:         strings.ToLower(strings.TrimSpace(email)),
		EmailVerified: emailVerified,
		Provider:      strings.TrimSpace(provider),
	}, nil
}

func (p *IdentityProvider) EnsureUser(ctx context.Context, email, displayName string) (string, error) {
	existing, err := p.authClient.GetUserByEmail(ctx, email)
	if err == nil && existing != nil {
		return existing.UID, nil
	}
	params := (&auth.UserToCreate{}).
		Email(email).
		EmailVerified(true).
		DisplayName(displayName)
	created, err := p.authClient.CreateUser(ctx, params)
	if err != nil {
		return "", fmt.Errorf("create firebase user: %w", err)
	}
	return created.UID, nil
}

func (p *IdentityProvider) EnableUser(ctx context.Context, firebaseUID string) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil
	}
	_, err := p.authClient.UpdateUser(ctx, firebaseUID, (&auth.UserToUpdate{}).Disabled(false))
	if err != nil {
		return fmt.Errorf("enable firebase user: %w", err)
	}
	return nil
}

func (p *IdentityProvider) DisableUser(ctx context.Context, firebaseUID string) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return nil
	}
	_, err := p.authClient.UpdateUser(ctx, firebaseUID, (&auth.UserToUpdate{}).Disabled(true))
	if err != nil {
		return fmt.Errorf("disable firebase user: %w", err)
	}
	return nil
}

func (p *IdentityProvider) UpdateEmail(ctx context.Context, firebaseUID, newEmail string) error {
	if strings.TrimSpace(firebaseUID) == "" {
		return fmt.Errorf("firebase uid is required")
	}
	_, err := p.authClient.UpdateUser(ctx, firebaseUID, (&auth.UserToUpdate{}).Email(strings.ToLower(strings.TrimSpace(newEmail))))
	if err != nil {
		return fmt.Errorf("update firebase user email: %w", err)
	}
	return nil
}

func (p *IdentityProvider) IssueDevIDToken(ctx context.Context, firebaseUID string) (*ports.AuthTokens, error) {
	customToken, err := p.authClient.CustomToken(ctx, firebaseUID)
	if err != nil {
		return nil, fmt.Errorf("create firebase custom token: %w", err)
	}

	payload, err := json.Marshal(map[string]any{
		"token":             customToken,
		"returnSecureToken": true,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal token exchange payload: %w", err)
	}

	url := "https://identitytoolkit.googleapis.com/v1/accounts:signInWithCustomToken?key=" + p.webAPIKey
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build token exchange request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("exchange custom token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read token exchange response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		slog.Error("firebase token exchange rejected", "status_code", resp.StatusCode)
		return nil, fmt.Errorf("firebase token exchange failed with status %d", resp.StatusCode)
	}

	var tokens ports.AuthTokens
	if err := json.Unmarshal(body, &tokens); err != nil {
		return nil, fmt.Errorf("decode firebase tokens: %w", err)
	}
	return &tokens, nil
}
