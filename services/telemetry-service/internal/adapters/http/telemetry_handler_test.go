package httpadapter_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpadapter "discareer.co.uk/telemetry-service/internal/adapters/http"
	"discareer.co.uk/telemetry-service/internal/adapters/memory"
	"discareer.co.uk/telemetry-service/internal/application"
	"discareer.co.uk/testkit"
)

func setupTelemetryMux(env string) (*http.ServeMux, *memory.Sink, *memory.Metrics) {
	sink := memory.NewSink()
	metrics := memory.NewMetrics()
	svc := application.NewTelemetryService(sink, metrics, env)
	mux := http.NewServeMux()
	httpadapter.NewHealthHandler("telemetry-service").RegisterRoutes(mux)
	httpadapter.NewTelemetryHandler(svc).RegisterRoutes(mux)
	return mux, sink, metrics
}

func TestTelemetryHandler_GoldenContractAndDualCaseDecoding(t *testing.T) {
	mux, sink, _ := setupTelemetryMux("development")

	// 1. camelCase payload with integer userId -> 202 golden match
	req := httptest.NewRequest(http.MethodPost, "/api/client-logs", strings.NewReader(`{
		"level": "error",
		"platform": "ios",
		"appVersion": "2.1.0",
		"buildNumber": "42",
		"osVersion": "iOS 18.2",
		"errorType": "NetworkError",
		"message": "Failed to fetch profile",
		"endpoint": "/api/users/me",
		"statusCode": 503,
		"userId": 101,
		"extraIgnoredField": true,
		"context": {"retry": 2}
	}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("got status %d, want 202 (body=%s)", rec.Code, rec.Body.String())
	}
	testkit.AssertJSONContract(t, rec.Body.Bytes(), "testdata/client_log_accepted.golden.json")
	if len(sink.Entries) != 1 || sink.Entries[0].AppVersion != "2.1.0" || sink.Entries[0].UserID != int64(101) {
		t.Fatalf("unexpected decoded camelCase entry: %+v", sink.Entries)
	}

	// 2. snake_case payload with string user_id -> 202
	req2 := httptest.NewRequest(http.MethodPost, "/api/client-logs", strings.NewReader(`{
		"app_version": "2.2.0",
		"error_type": "RenderError",
		"message": "Component crashed",
		"status_code": 500,
		"user_id": "fb_uid_99"
	}`))
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusAccepted {
		t.Fatalf("snake_case status = %d, want 202", rec2.Code)
	}
	if len(sink.Entries) != 2 || sink.Entries[1].AppVersion != "2.2.0" || sink.Entries[1].UserID != "fb_uid_99" {
		t.Fatalf("unexpected decoded snake_case entry: %+v", sink.Entries[1])
	}
}

func TestTelemetryHandler_ErrorValidationAndHealth(t *testing.T) {
	mux, _, _ := setupTelemetryMux("production")

	cases := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"malformed JSON", `{not json`, http.StatusBadRequest},
		{"empty body", ``, http.StatusBadRequest},
		{"body > 16 KiB", `{"message":"` + strings.Repeat("a", 17000) + `"}`, http.StatusRequestEntityTooLarge},
		{"missing message", `{"level":"error"}`, http.StatusUnprocessableEntity},
		{"invalid level", `{"level":"trace","message":"hi"}`, http.StatusUnprocessableEntity},
		{"non-integer statusCode", `{"message":"hi","statusCode":"500"}`, http.StatusUnprocessableEntity},
		{"float statusCode", `{"message":"hi","statusCode":500.5}`, http.StatusUnprocessableEntity},
		{"invalid userId object", `{"message":"hi","userId":{"id":1}}`, http.StatusUnprocessableEntity},
		{"context > 2048 bytes", `{"message":"hi","context":{"big":"` + strings.Repeat("x", 2050) + `"}}`, http.StatusUnprocessableEntity},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/client-logs", strings.NewReader(tc.body)))
			if rec.Code != tc.wantStatus {
				t.Fatalf("%s: got %d, want %d (body=%s)", tc.name, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}

	// Health endpoints
	for _, path := range []string{"/livez", "/readyz"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d, want 200", path, rec.Code)
		}
	}
}
