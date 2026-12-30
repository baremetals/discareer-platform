package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	httpadapter "discareer.co.uk/core-api/internal/adapters/http"
)

func TestHealthHandler_ReadyzRequiredVsOptionalChecks(t *testing.T) {
	okPing := func(context.Context) error { return nil }
	failPing := func(context.Context) error { return errors.New("down") }

	tests := []struct {
		name       string
		checks     []httpadapter.DependencyCheck
		wantCode   int
		wantStatus string
	}{
		{
			name: "all checks healthy -> 200 ready",
			checks: []httpadapter.DependencyCheck{
				{Name: "postgres", Ping: okPing},
				{Name: "completion_consumer", Ping: okPing, Optional: true},
			},
			wantCode:   http.StatusOK,
			wantStatus: "ready",
		},
		{
			name: "optional check fails -> 200 degraded (never pulls pod from endpoints)",
			checks: []httpadapter.DependencyCheck{
				{Name: "postgres", Ping: okPing},
				{Name: "completion_consumer", Ping: failPing, Optional: true},
			},
			wantCode:   http.StatusOK,
			wantStatus: "degraded",
		},
		{
			name: "required check fails -> 503 not_ready",
			checks: []httpadapter.DependencyCheck{
				{Name: "postgres", Ping: failPing},
				{Name: "completion_consumer", Ping: failPing, Optional: true},
			},
			wantCode:   http.StatusServiceUnavailable,
			wantStatus: "not_ready",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			httpadapter.NewHealthHandler("core-api", tc.checks...).RegisterRoutes(mux)

			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != tc.wantCode {
				t.Fatalf("got status %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
			var body struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body.Status != tc.wantStatus {
				t.Fatalf("got status %q, want %q", body.Status, tc.wantStatus)
			}
		})
	}
}
