package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type ctxKey string

const requestIDKey ctxKey = "request_id"

func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap preserves http.ResponseController / Flusher / Hijacker support.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func newFallbackRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func isHealthProbe(path string) bool {
	return path == "/livez" || path == "/readyz"
}

// normalizeRoute collapses numeric path segments (/api/users/42 -> /api/users/{id})
// to produce readable Tempo spans and prevent high-cardinality Prometheus metrics.
func normalizeRoute(path string) string {
	parts := strings.Split(path, "/")
	for i, seg := range parts {
		if seg != "" {
			if _, err := strconv.ParseInt(seg, 10, 64); err == nil {
				parts[i] = "{id}"
			}
		}
	}
	return strings.Join(parts, "/")
}

func HTTPMiddleware(serviceName string, next http.Handler) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		reqID := r.Header.Get("X-Request-Id")
		if reqID == "" {
			reqID = newFallbackRequestID()
		}
		w.Header().Set("X-Request-Id", reqID)

		ctx := context.WithValue(r.Context(), requestIDKey, reqID)
		span := trace.SpanFromContext(ctx)
		span.SetAttributes(attribute.String("request.id", reqID))

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))

		if isHealthProbe(r.URL.Path) && rec.status < 400 {
			return
		}

		slog.Info("http request",
			"service", serviceName,
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", float64(time.Since(start).Microseconds())/1000.0,
			"request_id", reqID,
			"trace_id", span.SpanContext().TraceID().String(),
		)
	})

	return otelhttp.NewHandler(
		inner,
		serviceName,
		otelhttp.WithFilter(func(r *http.Request) bool {
			return !isHealthProbe(r.URL.Path)
		}),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + normalizeRoute(r.URL.Path)
		}),
	)
}
