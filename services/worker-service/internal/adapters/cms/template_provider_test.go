package cmsadapter_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"discareer.co.uk/cms"
	cmsadapter "discareer.co.uk/worker-service/internal/adapters/cms"
)

func TestSanityTemplateProvider_GetTemplate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("$key") == `"missing"` {
			_, _ = w.Write([]byte(`{"result":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":{"key":"welcome_user","type":"system","title":"Welcome to discareer","messageTemplate":"Hi {first_name}, ready to start?","primaryButtonText":"Explore","secondaryButtonText":"Dismiss"}}`))
	}))
	defer srv.Close()

	client := cms.NewClient(cms.Config{
		ProjectID:  "proj123",
		Dataset:    "production",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})
	provider := cmsadapter.NewSanityTemplateProvider(client)

	tmpl, err := provider.GetTemplate(context.Background(), "welcome_user")
	if err != nil {
		t.Fatalf("GetTemplate failed: %v", err)
	}
	if tmpl == nil {
		t.Fatal("expected non-nil template")
	}
	if tmpl.Key != "welcome_user" || tmpl.Type != "system" || tmpl.Title != "Welcome to discareer" {
		t.Fatalf("unexpected metadata: %+v", tmpl)
	}
	if tmpl.MessageTemplate != "Hi {first_name}, ready to start?" {
		t.Fatalf("unexpected messageTemplate: %q", tmpl.MessageTemplate)
	}
	if tmpl.PrimaryButtonText != "Explore" || tmpl.SecondaryButtonText != "Dismiss" {
		t.Fatalf("unexpected button text: %+v", tmpl)
	}

	missing, err := provider.GetTemplate(context.Background(), "missing")
	if err != nil || missing != nil {
		t.Fatalf("expected (nil, nil) for missing template, got (%+v, %v)", missing, err)
	}
}
