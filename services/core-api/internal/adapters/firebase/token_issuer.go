package firebaseadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"google.golang.org/api/option"

	"discareer.co.uk/core-api/internal/ports"
)

type TokenIssuer struct {
	authClient *auth.Client
	webAPIKey  string
	httpClient *http.Client
}

func NewTokenIssuer(ctx context.Context, adminKeyJSON string, webAPIKey string) (*TokenIssuer, error) {
	app, err := firebase.NewApp(ctx, nil, option.WithCredentialsJSON([]byte(adminKeyJSON)))
	if err != nil {
		return nil, fmt.Errorf("init firebase app: %w", err)
	}
	authClient, err := app.Auth(ctx)
	if err != nil {
		return nil, fmt.Errorf("init firebase auth client: %w", err)
	}
	return &TokenIssuer{
		authClient: authClient,
		webAPIKey:  webAPIKey,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}, nil
}

func (t *TokenIssuer) IssueTokens(ctx context.Context, firebaseUID string) (*ports.AuthTokens, error) {
	customToken, err := t.authClient.CustomToken(ctx, firebaseUID)
	if err != nil {
		return nil, fmt.Errorf("create firebase custom token: %w", err)
	}

	payload, _ := json.Marshal(map[string]any{
		"token":             customToken,
		"returnSecureToken": true,
	})

	url := "https://identitytoolkit.googleapis.com/v1/accounts:signInWithCustomToken?key=" + t.webAPIKey
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("exchange custom token: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("firebase token exchange failed (%d): %s", resp.StatusCode, string(body))
	}

	var tokens ports.AuthTokens
	if err := json.Unmarshal(body, &tokens); err != nil {
		return nil, fmt.Errorf("decode firebase tokens: %w", err)
	}
	return &tokens, nil
}