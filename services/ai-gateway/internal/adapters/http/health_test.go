package httpadapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHealthHandler_CachedReadinessAndProbeFiltering(t *testing.T) {
	var pingCalls atomic.Int32
	h := NewHealthHandler(
		func() bool { return true },
		func(_ context.Context) error {
			pingCalls.Add(1)
			return nil
		},
		20*time.Second,
	)

	mux := http.NewServeMux()
	h.Register(mux)

	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", rec.Code)
		}
	}
	if got := pingCalls.Load(); got != 1 {
		t.Fatalf("expected cached redis ping count 1, got %d", got)
	}

	unready := NewHealthHandler(func() bool { return false }, nil, 20*time.Second)
	rec := httptest.NewRecorder()
	unready.Readyz(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when gemini uninitialized, got %d", rec.Code)
	}
}

func TestHealthHandler_RabbitMQDegradedStaysReady(t *testing.T) {
	h := NewHealthHandler(func() bool { return true }, nil, 20*time.Second, func() bool { return false })
	rec := httptest.NewRecorder()
	h.Readyz(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK when rabbitmq degraded so sync gRPC stays live, got %d", rec.Code)
	}
}
