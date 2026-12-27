package observability_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"discareer.co.uk/observability"
)

func TestHTTPMiddleware_RequestIDAndProbeFiltering(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(t.Context())
	}()

	var gotCtxReqID string
	var flusherWorked bool
	handler := observability.HTTPMiddleware("test-svc", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCtxReqID = observability.RequestIDFromContext(r.Context())
		if rc := http.NewResponseController(w); rc.Flush() == nil {
			flusherWorked = true
		}
		w.WriteHeader(http.StatusOK)
	}))

	// 1. Existing X-Request-Id echoed, propagated, and span recorded with normalized route
	req := httptest.NewRequest(http.MethodGet, "/api/users/42", nil)
	req.Header.Set("X-Request-Id", "req-abc-123")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get("X-Request-Id") != "req-abc-123" || gotCtxReqID != "req-abc-123" {
		t.Fatalf("expected req-abc-123 propagated, header=%q ctx=%q", rec.Header().Get("X-Request-Id"), gotCtxReqID)
	}
	if !flusherWorked {
		t.Fatalf("expected ResponseController.Flush to work via Unwrap()")
	}

	// 2. Missing X-Request-Id gets a generated fallback
	req2 := httptest.NewRequest(http.MethodGet, "/api/subscription/status", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Header().Get("X-Request-Id") == "" {
		t.Fatalf("expected fallback X-Request-Id to be generated")
	}

	// 3. Health probes (/livez, /readyz) must NOT emit spans
	for _, probePath := range []string{"/livez", "/readyz"} {
		pReq := httptest.NewRequest(http.MethodGet, probePath, nil)
		handler.ServeHTTP(httptest.NewRecorder(), pReq)
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected exactly 2 spans (probes filtered out), got %d", len(spans))
	}
	if spans[0].Name != "GET /api/users/{id}" {
		t.Fatalf("expected normalized span name 'GET /api/users/{id}', got %q", spans[0].Name)
	}
}
