package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"
)

const (
	crudRouteTimeout   = 10 * time.Second
	maxSubmitBodyBytes = 64 << 10 // 64 KiB
)

func withRouteTimeout(d time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeCustomResponse(w http.ResponseWriter, statusCode int, message string, data any) {
	writeJSON(w, statusCode, map[string]any{
		"data":       data,
		"message":    message,
		"statusCode": statusCode,
	})
}

func writeError(w http.ResponseWriter, statusCode int, detail string) {
	writeJSON(w, statusCode, map[string]string{
		"detail": detail,
	})
}

type DependencyCheck struct {
	Name     string
	Ping     func(ctx context.Context) error
	Optional bool
}

type HealthHandler struct {
	serviceName string
	checks      []DependencyCheck
	cacheTTL    time.Duration

	mu           sync.Mutex
	checkedAt    time.Time
	lastOK       bool
	lastError    map[string]string
	lastDegraded map[string]string
}

func NewHealthHandler(serviceName string, checks ...DependencyCheck) *HealthHandler {
	return &HealthHandler{
		serviceName: serviceName,
		checks:      checks,
		cacheTTL:    10 * time.Second,
	}
}

func (h *HealthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.livez)
	mux.HandleFunc("GET /readyz", h.readyz)
}

func (h *HealthHandler) livez(w http.ResponseWriter, _ *http.Request) {
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "alive",
		"service": h.serviceName,
		"pod":     host,
	})
}

func (h *HealthHandler) readyz(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	if time.Since(h.checkedAt) < h.cacheTTL {
		ok := h.lastOK
		errs := h.lastError
		degraded := h.lastDegraded
		h.mu.Unlock()
		h.respondReady(w, ok, errs, degraded)
		return
	}
	h.mu.Unlock()

	failures := make(map[string]string)
	degraded := make(map[string]string)
	for _, check := range h.checks {
		if check.Ping == nil {
			continue
		}
		pingCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		if err := check.Ping(pingCtx); err != nil {
			if check.Optional {
				degraded[check.Name] = "unavailable"
			} else {
				failures[check.Name] = "unavailable"
			}
		}
		cancel()
	}

	ok := len(failures) == 0
	h.mu.Lock()
	h.checkedAt = time.Now()
	h.lastOK = ok
	h.lastError = failures
	h.lastDegraded = degraded
	h.mu.Unlock()

	h.respondReady(w, ok, failures, degraded)
}

func (h *HealthHandler) respondReady(w http.ResponseWriter, ok bool, failures, degraded map[string]string) {
	host, _ := os.Hostname()
	if !ok {
		payload := map[string]any{
			"status":   "not_ready",
			"service":  h.serviceName,
			"pod":      host,
			"failures": failures,
		}
		if len(degraded) > 0 {
			payload["degraded"] = degraded
		}
		writeJSON(w, http.StatusServiceUnavailable, payload)
		return
	}
	if len(degraded) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "degraded",
			"service":  h.serviceName,
			"pod":      host,
			"degraded": degraded,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ready",
		"service": h.serviceName,
		"pod":     host,
	})
}
