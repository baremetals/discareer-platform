package httpadapter

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"
)

type DependencyCheck struct {
	Name string
	Ping func(ctx context.Context) error
}

type HealthHandler struct {
	serviceName string
	checks      []DependencyCheck
	cacheTTL    time.Duration

	mu        sync.Mutex
	checkedAt time.Time
	lastOK    bool
	lastError map[string]string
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
		h.mu.Unlock()
		h.respondReady(w, ok, errs)
		return
	}
	h.mu.Unlock()

	failures := make(map[string]string)
	for _, check := range h.checks {
		pingCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		if err := check.Ping(pingCtx); err != nil {
			failures[check.Name] = "unavailable"
		}
		cancel()
	}

	ok := len(failures) == 0
	h.mu.Lock()
	h.checkedAt = time.Now()
	h.lastOK = ok
	h.lastError = failures
	h.mu.Unlock()

	h.respondReady(w, ok, failures)
}

func (h *HealthHandler) respondReady(w http.ResponseWriter, ok bool, failures map[string]string) {
	host, _ := os.Hostname()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":   "not_ready",
			"service":  h.serviceName,
			"pod":      host,
			"failures": failures,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ready",
		"service": h.serviceName,
		"pod":     host,
	})
}
